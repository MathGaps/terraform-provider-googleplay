// Copyright (c) MathGaps
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"google.golang.org/api/androidpublisher/v3"

	"github.com/MathGaps/terraform-provider-googleplay/internal/play"
)

var (
	_ resource.Resource              = &dataSafetyResource{}
	_ resource.ResourceWithConfigure = &dataSafetyResource{}
)

// The columns of the Data safety CSV that identify and hold an answer, as Play
// Console's "Export to CSV" names them. The two that follow them (the answer
// requirement and the question's text) only explain the row.
var dataSafetyColumns = []string{
	"Question ID (machine readable)",
	"Response ID (machine readable)",
	"Response value",
}

// NewDataSafetyResource returns the googleplay_data_safety resource.
func NewDataSafetyResource() resource.Resource {
	return &dataSafetyResource{}
}

type dataSafetyResource struct {
	client *play.Client
}

type dataSafetyModel struct {
	ID           types.String `tfsdk:"id"`
	PackageName  types.String `tfsdk:"package_name"`
	SafetyLabels types.String `tfsdk:"safety_labels"`
}

func (r *dataSafetyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_data_safety"
}

func (r *dataSafetyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The answers to an app's Data safety form (Play Console's **App content**), which " +
			"Google Play shows in the Data safety section of the store listing.\n\n" +
			"~> **The API only writes the form.** It has no call that reads the answers back, so a change made in " +
			"Play Console is not detected: a plan compares the configuration with what this resource last wrote. " +
			"For the same reason the resource cannot be imported. Creating it replaces the answers the app has.\n\n" +
			"Destroying the resource removes it from state only, with a warning: a form cannot be deleted, and the " +
			"answers stay as they are.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The package name.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"package_name": schema.StringAttribute{
				MarkdownDescription: packageNameDescription + " Changing it replaces the resource.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:          packageNameValidators(),
			},
			"safety_labels": schema.StringAttribute{
				MarkdownDescription: "The content of the CSV file with the form's answers, usually read with `file()`. " +
					"Start from the file Play Console gives under **App content > Data safety > Export to CSV**; Google " +
					"describes the format in [Provide information for Google Play's Data safety section]" +
					"(https://support.google.com/googleplay/android-developer/answer/10787469).",
				Required:   true,
				Validators: []validator.String{dataSafetyCSVValidator{}},
			},
		},
	}
}

func (r *dataSafetyResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFromProviderData(req.ProviderData, &resp.Diagnostics)
}

// put writes the whole form. The call is not part of an edit.
func (r *dataSafetyResource) put(ctx context.Context, plan *dataSafetyModel) error {
	packageName := plan.PackageName.ValueString()
	_, err := r.client.Service.Applications.DataSafety(packageName, &androidpublisher.SafetyLabelsUpdateRequest{
		SafetyLabels: plan.SafetyLabels.ValueString(),
	}).Context(ctx).Do()
	if err != nil {
		return err
	}

	plan.ID = types.StringValue(packageName)

	return nil
}

func (r *dataSafetyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan dataSafetyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.put(ctx, &plan); err != nil {
		addAPIError(&resp.Diagnostics, "Unable to write the Data safety form", err)

		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Read keeps the state as it is: the API has no call that reads the form.
func (r *dataSafetyResource) Read(_ context.Context, _ resource.ReadRequest, _ *resource.ReadResponse) {
}

func (r *dataSafetyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan dataSafetyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.put(ctx, &plan); err != nil {
		addAPIError(&resp.Diagnostics, "Unable to write the Data safety form", err)

		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *dataSafetyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state dataSafetyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.AddWarning("The Data safety form was not deleted",
		"Google Play has no way to delete an app's Data safety form. The form of "+state.PackageName.ValueString()+
			" has been removed from state, and its answers stay in Play Console as they are.")
}

// dataSafetyCSVValidator checks at plan time what would otherwise only fail,
// or silently change the form, at apply: that the text is the CSV Play Console
// exports, with at least one answer and no row given twice.
type dataSafetyCSVValidator struct{}

func (dataSafetyCSVValidator) Description(context.Context) string {
	return "must be the content of a Data safety CSV file as Play Console exports it"
}

func (v dataSafetyCSVValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v dataSafetyCSVValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}

	if err := checkDataSafetyCSV(req.ConfigValue.ValueString()); err != nil {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid Data safety CSV", err.Error())
	}
}

func checkDataSafetyCSV(content string) error {
	// Every row must have as many fields as the header, which the reader checks.
	rows, err := csv.NewReader(strings.NewReader(content)).ReadAll()
	if err != nil {
		return fmt.Errorf("the text is not valid CSV: %w", err)
	}
	if len(rows) == 0 {
		return errors.New("the text is empty: expected the content of the file Play Console exports")
	}

	header := rows[0]
	for i, want := range dataSafetyColumns {
		if i >= len(header) || strings.TrimSpace(header[i]) != want {
			return fmt.Errorf("column %d of the first line must be %q, as in the file Play Console exports", i+1, want)
		}
	}

	answered := false
	seen := map[[2]string]bool{}
	for i, row := range rows[1:] {
		// A quoted field may span lines, so count rows rather than lines.
		number := i + 2
		if row[0] == "" {
			return fmt.Errorf("row %d has no question id", number)
		}
		key := [2]string{row[0], row[1]}
		if seen[key] {
			return fmt.Errorf("row %d repeats question %q, response %q", number, row[0], row[1])
		}
		seen[key] = true
		answered = answered || row[2] != ""
	}
	if !answered {
		return errors.New("no question is answered: every response value is empty")
	}

	return nil
}
