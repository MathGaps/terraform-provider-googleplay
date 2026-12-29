// Copyright (c) MathGaps
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"net/url"
	"strings"
	"unicode"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"google.golang.org/api/androidpublisher/v3"

	"github.com/MathGaps/terraform-provider-googleplay/internal/play"
)

var (
	_ resource.ResourceWithConfigure   = &contactWebsiteResource{}
	_ resource.ResourceWithImportState = &contactWebsiteResource{}
)

// NewContactWebsiteResource manages the app-wide website shown in Google Play.
func NewContactWebsiteResource() resource.Resource {
	return &contactWebsiteResource{}
}

type contactWebsiteResource struct {
	client *play.Client
}

type contactWebsiteModel struct {
	ID          types.String `tfsdk:"id"`
	PackageName types.String `tfsdk:"package_name"`
	Website     types.String `tfsdk:"website"`
}

func (r *contactWebsiteResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_contact_website"
}

func (r *contactWebsiteResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The public contact website for an app, shared by all listing languages. " +
			"Manage one website per package. Creating or updating the resource patches only `contactWebsite` " +
			"in an app edit, preserving the contact email, phone and default language. " +
			"Import an existing website by package name to review changes before applying them. " +
			"Destroying the resource leaves the website in Google Play.\n\n" +
			"Google Play rejects the commit if a review is already in progress. " +
			"Check Publishing overview in Play Console before applying, as other unsent changes may be submitted together. " +
			"If Google Play requires manual review submission, send the saved change from Publishing overview in Play Console.",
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
			"website": schema.StringAttribute{
				MarkdownDescription: "An absolute HTTP or HTTPS URL without embedded credentials.",
				Required:            true,
				Validators:          []validator.String{contactWebsiteValidator{}},
			},
		},
	}
}

func (r *contactWebsiteResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFromProviderData(req.ProviderData, &resp.Diagnostics)
}

func (r *contactWebsiteResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.apply(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *contactWebsiteResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	r.apply(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *contactWebsiteResource) apply(ctx context.Context, plan tfsdk.Plan, state *tfsdk.State, diags *diag.Diagnostics) {
	var data contactWebsiteModel
	diags.Append(plan.Get(ctx, &data)...)
	if diags.HasError() {
		return
	}

	pkg := data.PackageName.ValueString()
	err := r.client.CommitEditUnlessInReview(ctx, pkg, func(editID string) error {
		_, err := r.client.Service.Edits.Details.Patch(pkg, editID, &androidpublisher.AppDetails{
			ContactWebsite: data.Website.ValueString(),
		}).Context(ctx).Do()

		return err
	})
	if err != nil {
		addAPIError(diags, "Unable to write the contact website", err)

		return
	}

	data.ID = data.PackageName
	diags.Append(state.Set(ctx, &data)...)
}

func (r *contactWebsiteResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data contactWebsiteModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	pkg := data.PackageName.ValueString()
	var details *androidpublisher.AppDetails
	err := r.client.ReadEdit(ctx, pkg, func(editID string) error {
		var err error
		details, err = r.client.Service.Edits.Details.Get(pkg, editID).Context(ctx).Do()

		return err
	})
	if play.IsNotFound(err) || (err == nil && details.ContactWebsite == "") {
		resp.State.RemoveResource(ctx)

		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "Unable to read the contact website", err)

		return
	}

	data.ID = data.PackageName
	data.Website = types.StringValue(details.ContactWebsite)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

// Delete only stops managing the website. The framework removes the state.
func (r *contactWebsiteResource) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
}

func (r *contactWebsiteResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !packageNamePattern.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import id", "Use the Android package name, for example com.example.app.")

		return
	}

	resource.ImportStatePassthroughID(ctx, path.Root("package_name"), req, resp)
}

type contactWebsiteValidator struct{}

func (v contactWebsiteValidator) Description(_ context.Context) string {
	return "Use an absolute HTTP or HTTPS URL with a host and no embedded credentials or whitespace."
}

func (v contactWebsiteValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v contactWebsiteValidator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsUnknown() || req.ConfigValue.IsNull() {
		return
	}

	raw := req.ConfigValue.ValueString()
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || strings.IndexFunc(raw, unicode.IsSpace) >= 0 {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid contact website", v.Description(ctx))
	}
}
