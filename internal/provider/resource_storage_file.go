// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

func init() {
	resources = append(resources, func() resource.Resource { return &storageFileResource{} })
}

var (
	sha256RE   = regexp.MustCompile(`^[0-9a-f]{64}$`)
	fileNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,199}$`)
)

// storageFileResource is a file of a node's storage — an ISO image, a container template, a disk image to import —
// downloaded by the node from an address or uploaded through the controller.
type storageFileResource struct{ base }

var (
	_ resource.ResourceWithImportState    = &storageFileResource{}
	_ resource.ResourceWithValidateConfig = &storageFileResource{}
)

type storageFileModel struct {
	ID         types.String `tfsdk:"id"`
	Cluster    types.String `tfsdk:"cluster"`
	Node       types.String `tfsdk:"node"`
	Storage    types.String `tfsdk:"storage"`
	Content    types.String `tfsdk:"content"`
	URL        types.String `tfsdk:"url"`
	SourceFile types.String `tfsdk:"source_file"`
	Filename   types.String `tfsdk:"filename"`
	Checksum   types.String `tfsdk:"checksum"`
	VolID      types.String `tfsdk:"volid"`
	Size       types.Int64  `tfsdk:"size"`
}

func (r *storageFileResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_storage_file"
}

func (r *storageFileResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A file of a node's storage — an ISO image, a container template, a disk image to import " +
			"— downloaded by the node from an address (`url`) or uploaded through the controller (`source_file`). " +
			"Every attribute replaces it; a changed file is seen through `checksum` (`filesha256()` of the source " +
			"file). Destroying it deletes it from the storage.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: keepID,
				MarkdownDescription: "`c1/evi01/local/iso/debian-13.iso`."},
			"cluster": schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "The cluster: `c1`."},
			"node":    schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "The node: `evi01`."},
			"storage": schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "The node's storage: `local`."},
			"content": schema.StringAttribute{Required: true, PlanModifiers: replace,
				MarkdownDescription: "`iso`, `vztmpl` (a container template) or `import` (a disk image).",
				Validators:          []validator.String{stringvalidator.OneOf("iso", "vztmpl", "import")}},
			"url": schema.StringAttribute{Optional: true, PlanModifiers: replace,
				MarkdownDescription: "An `http(s)://` address the node downloads it from (not the platform's own)."},
			"source_file": schema.StringAttribute{Optional: true, PlanModifiers: replace,
				MarkdownDescription: "A local file uploaded through the controller."},
			"filename": schema.StringAttribute{Optional: true, Computed: true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace(),
					stringplanmodifier.UseStateForUnknown()},
				MarkdownDescription: "Its name on the storage; left out — the address's or the source file's.",
				Validators: []validator.String{stringvalidator.RegexMatches(fileNameRE,
					"must be Latin letters, digits, . _ + - (a letter or a digit first)")}},
			"checksum": schema.StringAttribute{Optional: true, PlanModifiers: replace,
				MarkdownDescription: "Its SHA-256 (lower case): checked by the node (a download) or before the upload.",
				Validators:          []validator.String{stringvalidator.RegexMatches(sha256RE, "must be 64 lower-case hex digits")}},
			"volid": schema.StringAttribute{Computed: true, PlanModifiers: keepID,
				MarkdownDescription: "Its volume: `local:iso/debian-13.iso` (a VM's `source`)."},
			"size": schema.Int64Attribute{Computed: true,
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}, MarkdownDescription: "Bytes."},
		},
	}
}

func (r *storageFileResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m storageFileModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || m.URL.IsUnknown() || m.SourceFile.IsUnknown() {
		return
	}
	if m.URL.IsNull() == m.SourceFile.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("url"), "url or source_file",
			"Give one: the address the node downloads it from, or the local file uploaded.")
	}
}

func (r *storageFileResource) contentPath(m storageFileModel) string {
	return "/storages/" + url.PathEscape(m.Cluster.ValueString()) + "/" + url.PathEscape(m.Node.ValueString()) + "/" +
		url.PathEscape(m.Storage.ValueString()) + "/content"
}

// name is its name on the storage: given, or the address's (or the source file's) last part.
func (r *storageFileResource) name(m storageFileModel) string {
	if known(m.Filename) {
		return m.Filename.ValueString()
	}
	if known(m.URL) {
		if u, err := url.Parse(m.URL.ValueString()); err == nil {
			return filepath.Base(u.Path)
		}
	}
	return filepath.Base(m.SourceFile.ValueString())
}

func (r *storageFileResource) read(ctx context.Context, m *storageFileModel, diags *diag.Diagnostics) bool {
	resp, err := r.c.Do(ctx, client.Request{Path: r.contentPath(*m)})
	if err != nil {
		if client.IsNotFound(err) {
			return false
		}
		fail(diags, "Cannot read the storage", err)
		return true
	}
	var got struct {
		Items []struct {
			VolID string `json:"volid"`
			Size  *int64 `json:"size"`
		} `json:"items"`
	}
	if err := resp.JSON(&got); err != nil {
		diags.AddError("Cannot read the storage", err.Error())
		return true
	}
	volid := m.Storage.ValueString() + ":" + m.Content.ValueString() + "/" + r.name(*m)
	for _, it := range got.Items {
		if it.VolID == volid {
			m.VolID, m.Filename = types.StringValue(volid), types.StringValue(r.name(*m))
			m.ID = types.StringValue(strings.Join([]string{m.Cluster.ValueString(), m.Node.ValueString(),
				m.Storage.ValueString(), m.Content.ValueString(), r.name(*m)}, "/"))
			m.Size = types.Int64Null()
			if it.Size != nil {
				m.Size = types.Int64Value(*it.Size)
			}
			return true
		}
	}
	return false
}

// upload sends the source file through the controller (checked against checksum first, its SHA-256 sent).
func (r *storageFileResource) upload(ctx context.Context, m storageFileModel) error {
	f, err := os.Open(m.SourceFile.ValueString())
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	sum := hex.EncodeToString(h.Sum(nil))
	if known(m.Checksum) && m.Checksum.ValueString() != sum {
		return fmt.Errorf("%s has SHA-256 %s, not %s", m.SourceFile.ValueString(), sum, m.Checksum.ValueString())
	}
	_, _, err = r.c.Change(ctx, client.Request{Method: "PUT", Path: r.contentPath(m) + "/upload/" + url.PathEscape(r.name(m)),
		Query: url.Values{"content": {m.Content.ValueString()}, "sha256": {sum}}, Raw: f,
		ContentType: "application/octet-stream", Once: true})
	return err
}

func (r *storageFileResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m storageFileModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, vmTimeout)
	defer cancel()
	probe := m
	if r.read(ctx, &probe, &resp.Diagnostics) {
		if !resp.Diagnostics.HasError() {
			resp.Diagnostics.AddError("The file exists", "Import it: terraform import <address> "+probe.ID.ValueString())
		}
		return
	}
	var err error
	if known(m.URL) {
		body := map[string]any{"url": m.URL.ValueString(), "content": m.Content.ValueString(), "filename": r.name(m)}
		if known(m.Checksum) {
			body["checksum"] = m.Checksum.ValueString()
		}
		_, _, err = r.c.Change(ctx, client.Request{Method: "POST", Path: r.contentPath(m) + "/download", Body: body})
	} else {
		err = r.upload(ctx, m)
	}
	if err != nil {
		fail(&resp.Diagnostics, "Cannot put the file on the storage", err)
		return
	}
	if !r.read(ctx, &m, &resp.Diagnostics) {
		resp.Diagnostics.AddError("The file is not on the storage", "The node's task ended, the storage does not "+
			"list "+m.Storage.ValueString()+":"+m.Content.ValueString()+"/"+r.name(m)+".")
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *storageFileResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m storageFileModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	if !r.read(ctx, &m, &resp.Diagnostics) {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

// Update has nothing to do: every attribute replaces the file.
func (r *storageFileResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.AddError("A file is not changed", "Every attribute of a storage file replaces it.")
}

func (r *storageFileResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m storageFileModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	_, _, err := r.c.Change(ctx, client.Request{Method: "POST", Path: r.contentPath(m) + "/delete",
		Body: map[string]any{"volid": m.VolID.ValueString(), "confirm": r.name(m)}})
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Cannot delete the file", err)
	}
}

func (r *storageFileResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := strings.Split(req.ID, "/")
	if len(parts) != 5 || slicesHasEmpty(parts) {
		resp.Diagnostics.AddError("Bad import id", "«cluster/node/storage/content/filename» is expected")
		return
	}
	for i, k := range []string{"cluster", "node", "storage", "content", "filename"} {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(k), parts[i])...)
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

func slicesHasEmpty(parts []string) bool {
	for _, p := range parts {
		if p == "" {
			return true
		}
	}
	return false
}
