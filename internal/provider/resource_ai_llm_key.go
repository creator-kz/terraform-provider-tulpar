// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

func init() {
	resources = append(resources, func() resource.Resource { return &aiLlmKeyResource{base: needing("ai")} })
}

// aiLlmKeyResource is the API key of the assistant's language model («AI-ассистент»): written only; destroying the
// resource removes the key.
type aiLlmKeyResource struct{ base }

var _ resource.ResourceWithImportState = &aiLlmKeyResource{}

type aiLlmKeyModel struct {
	ID              types.String `tfsdk:"id"`
	APIKeyWO        types.String `tfsdk:"api_key_wo"`
	APIKeyWOVersion types.Int64  `tfsdk:"api_key_wo_version"`
	KeySet          types.Bool   `tfsdk:"key_set"`
}

func (r *aiLlmKeyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ai_llm_key"
}

func (r *aiLlmKeyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The API key of the language model of the AI assistant («AI-ассистент»; the model's " +
			"address and name are settings — `tulpar_settings` of the section `ai`). Written only; a key removed in " +
			"the console is written again by the next apply. Destroying the resource removes the key. Rights: " +
			"«Настройки консоли» (settings.manage) at «/»; the licence's function «AI».",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: keepID, MarkdownDescription: "`llm-key`."},
			"api_key_wo": schema.StringAttribute{Required: true, Sensitive: true, WriteOnly: true,
				Validators: []validator.String{stringvalidator.LengthBetween(1, 500)},
				MarkdownDescription: "The key: printable ASCII without spaces. Write-only (Terraform 1.11+ or " +
					"OpenTofu 1.11+): never in the plan or the state; written when the resource is made and when " +
					"`api_key_wo_version` changes."},
			"api_key_wo_version": schema.Int64Attribute{Optional: true,
				MarkdownDescription: "Change it (1, 2, …) to write `api_key_wo` again."},
			"key_set": schema.BoolAttribute{Computed: true,
				PlanModifiers:       []planmodifier.Bool{keepUnlessWritten{versions: []string{"api_key_wo_version"}}},
				MarkdownDescription: "Whether the site keeps the key (it is never read back)."},
		},
	}
}

// keySet: whether the site keeps the key.
func (r *aiLlmKeyResource) keySet(ctx context.Context, diags *diag.Diagnostics) bool {
	resp, err := r.c.Do(ctx, client.Request{Path: "/ai"})
	if err != nil {
		fail(diags, "Cannot read the AI assistant", err)
		return false
	}
	var got struct {
		KeySet bool `json:"key_set"`
	}
	if err := resp.JSON(&got); err != nil {
		fail(diags, "Cannot read the AI assistant", err)
		return false
	}
	return got.KeySet
}

func (r *aiLlmKeyResource) write(ctx context.Context, cfg getter, diags *diag.Diagnostics) {
	key := configString(ctx, cfg, "api_key_wo", diags)
	if key.IsNull() || key.IsUnknown() {
		diags.AddAttributeError(path.Root("api_key_wo"), "No key",
			"The key is written only: give api_key_wo (Terraform 1.11+ or OpenTofu 1.11+).")
		return
	}
	if _, _, err := r.c.Change(ctx, client.Request{Method: "PUT", Path: "/ai/llm-key",
		Body: map[string]any{"api_key": key.ValueString()}}); err != nil {
		fail(diags, "Cannot write the language model's key", err)
	}
}

func (r *aiLlmKeyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m aiLlmKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	r.write(ctx, req.Config, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	m.ID, m.APIKeyWO = types.StringValue("llm-key"), types.StringNull()
	m.KeySet = types.BoolValue(r.keySet(ctx, &resp.Diagnostics))
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

// Read: a key removed in the console is gone — the next apply writes it again.
func (r *aiLlmKeyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m aiLlmKeyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	set := r.keySet(ctx, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if !set {
		resp.State.RemoveResource(ctx)
		return
	}
	m.KeySet, m.APIKeyWO = types.BoolValue(true), types.StringNull()
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *aiLlmKeyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m aiLlmKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	if versionChanged(ctx, req.State, req.Plan, "api_key_wo_version", &resp.Diagnostics) {
		r.write(ctx, req.Config, &resp.Diagnostics)
		if resp.Diagnostics.HasError() {
			return
		}
	}
	m.APIKeyWO = types.StringNull()
	m.KeySet = types.BoolValue(r.keySet(ctx, &resp.Diagnostics))
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *aiLlmKeyResource) Delete(ctx context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	if !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	if _, _, err := r.c.Change(ctx, client.Request{Method: "DELETE", Path: "/ai/llm-key"}); err != nil &&
		!client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Cannot remove the language model's key", err)
	}
}

func (r *aiLlmKeyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if req.ID != "llm-key" {
		resp.Diagnostics.AddError("Bad import id", "the site has one key of the language model: import it as «llm-key»")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), "llm-key")...)
}
