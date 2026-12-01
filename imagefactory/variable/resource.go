// Copyright 2022-2024 Nordcloud Oy or its affiliates. All Rights Reserved.

package variable

import (
	"context"
	"errors"

	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"

	"github.com/nordcloud/terraform-provider-imagefactory/pkg/config"
	"github.com/nordcloud/terraform-provider-imagefactory/pkg/graphql"
	"github.com/nordcloud/terraform-provider-imagefactory/pkg/helper/mutexkv"
	"github.com/nordcloud/terraform-provider-imagefactory/pkg/sdk"
)

// This is a global MutexKV for use within this plugin.
var variableMutexKV = mutexkv.NewMutexKV("variable")

func Resource() *schema.Resource {
	return &schema.Resource{
		CreateContext: create,
		ReadContext:   read,
		UpdateContext: update,
		DeleteContext: delete,
		Schema:        variableSchema,
		Description:   "The resource ID is the variable name in the customer selected by the provider credentials. Import using that name, not a legacy fingerprint. The API does not return the variable value; supply it in your configuration.",
		Importer: &schema.ResourceImporter{
			StateContext: importByName,
		},
	}
}

func importByName(_ context.Context, d *schema.ResourceData, _ interface{}) ([]*schema.ResourceData, error) {
	if err := d.Set("name", d.Id()); err != nil {
		return nil, err
	}
	return []*schema.ResourceData{d}, nil
}

func create(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
	c := m.(*config.Config)
	variableName := d.Get("name").(string)
	variableValue := d.Get("value").(string)

	variableMutexKV.Lock(ctx, variableName)
	defer variableMutexKV.Unlock(ctx, variableName)

	input := sdk.NewVariable{
		Name:  graphql.String(variableName),
		Value: graphql.String(variableValue),
	}

	variable, err := c.APIClient.CreateVariable(input)
	if err != nil {
		return diag.FromErr(err)
	}

	return setProps(d, variable)
}

func read(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics { // nolint: dupl
	c := m.(*config.Config)
	variableName := d.Get("name").(string)

	// Legacy IDs are fingerprints, not lookup keys. Import sets name explicitly.
	if variableName == "" {
		return diag.Errorf("variable name is missing from state; verify the name before re-importing")
	}

	variable, err := c.APIClient.GetVariable(variableName)
	if errors.Is(err, sdk.ErrVariableNotFound) {
		d.SetId("")
		return nil
	}
	if err != nil {
		return diag.FromErr(err)
	}

	return setProps(d, variable)
}

func update(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics { // nolint: dupl
	c := m.(*config.Config)
	o, n := d.GetChange("name")
	oldVariableName := o.(string)
	newVariableName := n.(string)
	variableValue := d.Get("value").(string)

	variableMutexKV.Lock(ctx, newVariableName)
	defer variableMutexKV.Unlock(ctx, newVariableName)

	if oldVariableName != newVariableName {
		if err := c.APIClient.DeleteVariable(oldVariableName); err != nil {
			return diag.FromErr(err)
		}
	}

	input := sdk.VariableChanges{
		Name:  graphql.String(newVariableName),
		Value: graphql.String(variableValue),
	}

	variable, err := c.APIClient.UpdateVariable(input)
	if err != nil {
		return diag.FromErr(err)
	}

	return setProps(d, variable)
}

func delete(ctx context.Context, d *schema.ResourceData, m interface{}) diag.Diagnostics {
	var diags diag.Diagnostics
	c := m.(*config.Config)
	variableName := d.Get("name").(string)

	variableMutexKV.Lock(ctx, variableName)
	defer variableMutexKV.Unlock(ctx, variableName)

	if err := c.APIClient.DeleteVariable(variableName); err != nil {
		return diag.FromErr(err)
	}

	return diags
}

func setProps(d *schema.ResourceData, v sdk.Variable) diag.Diagnostics {
	if v.Name == "" {
		return diag.Errorf("ImageFactory returned a variable without a name")
	}
	if err := d.Set("name", string(v.Name)); err != nil {
		return diag.FromErr(err)
	}
	d.SetId(string(v.Name))
	return nil
}
