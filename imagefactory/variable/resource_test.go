// Copyright 2026 Nordcloud Oy or its affiliates. All Rights Reserved.

package variable

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"

	"github.com/nordcloud/terraform-provider-imagefactory/pkg/config"
)

type apiStep struct {
	operation, name, value, response string
}

func mockAPI(t *testing.T, steps ...apiStep) *config.Config {
	t.Helper()
	calls := make(chan struct{}, len(steps))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Query     string
			Variables struct{ Input map[string]string }
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error("invalid GraphQL request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		i := len(calls)
		if i >= len(steps) {
			t.Error("unexpected API call")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		step := steps[i]
		calls <- struct{}{}
		nameKey := "name"
		if step.operation == "GetVariable" || step.operation == "DeleteVariable" {
			nameKey = "variableName"
		}
		if !strings.Contains(request.Query, " "+step.operation+"(") ||
			request.Variables.Input[nameKey] != step.name || request.Variables.Input["value"] != step.value {
			t.Errorf("unexpected request for step %d; expected %s", i, step.operation)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, step.response)
	}))
	t.Cleanup(func() {
		server.Close()
		if len(calls) != len(steps) {
			t.Errorf("got %d API calls, want %d", len(calls), len(steps))
		}
	})
	return config.NewTerraformConfig(server.URL, "dummy/key")
}

func variableResponse(field, name, hash string) string {
	return fmt.Sprintf(`{"data":{"%s":{"name":%q,"hash":%q}}}`, field, name, hash)
}

func oldState() *terraform.InstanceState {
	return &terraform.InstanceState{ID: "legacy-id", Attributes: map[string]string{
		"id": "legacy-id", "name": "FIRST", "value": "dummy-value",
	}}
}

func variableConfig(name, value string) *terraform.ResourceConfig {
	return terraform.NewResourceConfigRaw(map[string]interface{}{"name": name, "value": value})
}

func TestCreateUsesNameForID(t *testing.T) {
	for _, hash := range []string{"legacy-id", "***"} {
		t.Run(hash, func(t *testing.T) {
			ctx, resource := context.Background(), Resource()
			meta := mockAPI(t,
				apiStep{"CreateVariable", "FIRST", "dummy-value", variableResponse("createVariable", "FIRST", hash)},
				apiStep{"CreateVariable", "SECOND", "dummy-value", variableResponse("createVariable", "SECOND", hash)},
			)
			for _, name := range []string{"FIRST", "SECOND"} {
				diff, err := resource.Diff(ctx, nil, variableConfig(name, "dummy-value"), meta)
				if err != nil {
					t.Fatal(err)
				}
				state, diags := resource.Apply(ctx, nil, diff, meta)
				if diags.HasError() || state == nil || state.ID != name {
					t.Fatalf("create %s did not set ID to the variable name: %v", name, diags)
				}
			}
		})
	}
}

func TestRefreshMigratesLegacyIDWithoutResourceDiff(t *testing.T) {
	ctx, resource := context.Background(), Resource()
	meta := mockAPI(t, apiStep{"GetVariable", "FIRST", "", variableResponse("variable", "FIRST", "***")})
	state, diags := resource.RefreshWithoutUpgrade(ctx, oldState(), meta)
	if diags.HasError() || state == nil || state.ID != "FIRST" || state.Attributes["id"] != "FIRST" {
		t.Fatalf("refresh did not migrate ID to the saved name: %v", diags)
	}
	diff, err := resource.Diff(ctx, state, variableConfig("FIRST", "dummy-value"), meta)
	if err != nil || (diff != nil && !diff.Empty()) {
		t.Fatal("matching configuration must not change the resource after ID migration")
	}
}

func TestImportSetsNameBeforeFirstRead(t *testing.T) {
	ctx, resource := context.Background(), Resource()
	meta := mockAPI(t, apiStep{"GetVariable", "FIRST", "", variableResponse("variable", "FIRST", "***")})
	d := resource.Data(nil)
	d.SetId("FIRST")
	imported, err := resource.Importer.StateContext(ctx, d, meta)
	if err != nil || len(imported) != 1 || imported[0].Get("name") != "FIRST" {
		t.Fatalf("import did not set name from import ID: %v", err)
	}
	state, diags := resource.RefreshWithoutUpgrade(ctx, imported[0].State(), meta)
	if diags.HasError() || state == nil || state.ID != "FIRST" {
		t.Fatalf("first read after import did not preserve name-based ID: %v", diags)
	}
}

func TestRefreshOnlyRemovesStateForConfirmedMissingVariable(t *testing.T) {
	for _, tt := range []struct {
		name, response string
		missing        bool
	}{
		{"missing", `{"data":null,"errors":[{"path":["variable"],"extensions":{"code":"NOT_FOUND"}}]}`, true},
		{"forbidden", `{"data":null,"errors":[{"path":["variable"],"extensions":{"code":"FORBIDDEN"}}]}`, false},
		{"server error", `{"data":null,"errors":[{"path":["variable"],"extensions":{"code":"SERVER_ERROR"}}]}`, false},
		{"ambiguous null", `{"data":{"variable":null}}`, false},
		{"missing without path", `{"data":null,"errors":[{"extensions":{"code":"NOT_FOUND"}}]}`, false},
		{"mixed errors", `{"data":null,"errors":[{"path":["variable"],"extensions":{"code":"NOT_FOUND"}},{"extensions":{"code":"SERVER_ERROR"}}]}`, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, resource := context.Background(), Resource()
			meta := mockAPI(t, apiStep{"GetVariable", "FIRST", "", tt.response})
			d := resource.Data(oldState())
			diags := resource.ReadContext(ctx, d, meta)
			if tt.missing {
				if diags.HasError() || d.Id() != "" {
					t.Fatal("confirmed missing variable should clear the ID without an error")
				}
			} else if !diags.HasError() || d.Id() != "legacy-id" {
				t.Fatal("unconfirmed absence should return an error and preserve the ID")
			}
		})
	}
}

func TestRefreshWithNoSavedNamePreservesLegacyID(t *testing.T) {
	state := oldState()
	state.Attributes["name"] = ""
	resource := Resource()
	d := resource.Data(state)
	if diags := resource.ReadContext(context.Background(), d, mockAPI(t)); !diags.HasError() || d.Id() != "legacy-id" {
		t.Fatal("missing name should return an error without guessing or clearing the ID")
	}
}

func TestUpdateAndRenameUseNameForID(t *testing.T) {
	for _, tt := range []struct {
		name, target string
		steps        []apiStep
		wantError    bool
	}{
		{"value only", "FIRST", []apiStep{{"UpdateVariable", "FIRST", "new-dummy-value", variableResponse("updateVariable", "FIRST", "changed-legacy-id")}}, false},
		{"rename to existing name", "SECOND", []apiStep{
			{"DeleteVariable", "FIRST", "", `{"data":{"deleteVariable":true}}`},
			{"UpdateVariable", "SECOND", "new-dummy-value", variableResponse("updateVariable", "SECOND", "***")},
		}, false},
		{"rename to missing name", "SECOND", []apiStep{
			{"DeleteVariable", "FIRST", "", `{"data":{"deleteVariable":true}}`},
			{"UpdateVariable", "SECOND", "new-dummy-value", `{"data":null,"errors":[{"path":["updateVariable"],"extensions":{"code":"NOT_FOUND"}}]}`},
		}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, resource := context.Background(), Resource()
			meta := mockAPI(t, tt.steps...)
			prior := oldState()
			prior.ID, prior.Attributes["id"] = "FIRST", "FIRST"
			diff, err := resource.Diff(ctx, prior, variableConfig(tt.target, "new-dummy-value"), meta)
			if err != nil {
				t.Fatal(err)
			}
			state, diags := resource.Apply(ctx, prior, diff, meta)
			if tt.wantError {
				if !diags.HasError() || state == nil || state.ID != "FIRST" {
					t.Fatal("failed rename should return an error without publishing the new ID")
				}
			} else if diags.HasError() || state == nil || state.ID != tt.target {
				t.Fatalf("update did not set the expected name-based ID: %v", diags)
			}
		})
	}
}

func TestDeleteLegacyStateAddressesVariableByName(t *testing.T) {
	meta := mockAPI(t, apiStep{"DeleteVariable", "FIRST", "", `{"data":{"deleteVariable":true}}`})
	state, diags := Resource().Apply(context.Background(), oldState(), &terraform.InstanceDiff{Destroy: true}, meta)
	if diags.HasError() || (state != nil && state.ID != "") {
		t.Fatalf("delete did not remove variable from state: %v", diags)
	}
}
