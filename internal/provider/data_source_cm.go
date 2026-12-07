// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

func init() {
	dataSources = append(dataSources,
		newList(listSpec{typeName: "ansible_runs", desc: "The last runs of Ansible — of templates, commands, Puppet " +
			"agents' installations — newest first, with their outcome. A run itself is an action of the API " +
			"(`POST /cm/ansible/templates/{name}/run`). Needs Tulpar 1.35.0+ and the licence's function «cm».",
			path: "/cm/ansible/runs", need: "cm", items: "runs",
			args: []arg{{name: "status", desc: "Only `running`, `succeeded`, `failed` or `cancelled` ones."}},
			fields: []field{
				{name: "id", typ: str, desc: "The run (its task: `/tasks/{id}`)."},
				{name: "kind", typ: str, desc: "`template`, `adhoc` or `puppet-agent`."},
				{name: "name", typ: str, desc: "The template or what ran."},
				{name: "status", typ: str, desc: "`running`, `succeeded`, `failed` or `cancelled`."},
				{name: "user", typ: str, desc: "Who ran it."}, {name: "trigger", typ: str, desc: "How it was run."},
				{name: "inventory", typ: str, desc: "The inventory."}, {name: "project", typ: str, desc: "The project."},
				{name: "playbook", typ: str, desc: "The playbook."},
				{name: "limit", typ: str, desc: "The hosts it was limited to."},
				{name: "module", typ: str, desc: "A command's module."},
				{name: "check", typ: boo, desc: "A dry run."},
				{name: "started", typ: i64, desc: "When it started (Unix time)."},
				{name: "rc", typ: i64, desc: "The exit code of ansible-playbook (none — running)."},
				{name: "runner", typ: str, desc: "The runner that ran it."}}}),
		func() datasource.DataSource { return &cmInstancesDataSource{} },
	)
}

// cmInstancesDataSource is what configuration management runs on: the runners of the service «Ansible», the
// instances of «Jenkins» and the servers of «Puppet» — the `instance` of the Jenkins and Puppet resources.
type cmInstancesDataSource struct{ c *client.Client }

var (
	cmMemberType  = types.ObjectType{AttrTypes: map[string]attr.Type{"name": types.StringType, "ip": types.StringType}}
	cmJenkinsType = types.ObjectType{AttrTypes: map[string]attr.Type{"name": types.StringType,
		"members": types.ListType{ElemType: cmAgentType}}}
	cmAgentType = types.ObjectType{AttrTypes: map[string]attr.Type{"name": types.StringType, "ip": types.StringType,
		"role": types.StringType}}
	cmPuppetType = types.ObjectType{AttrTypes: map[string]attr.Type{"name": types.StringType, "fqdn": types.StringType,
		"endpoint": types.StringType}}
)

func (d *cmInstancesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest,
	resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_cm_instances"
}

func (d *cmInstancesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	member := schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
		"name": schema.StringAttribute{Computed: true, MarkdownDescription: "The VM."},
		"ip":   schema.StringAttribute{Computed: true, MarkdownDescription: "Its address."}}}
	resp.Schema = schema.Schema{
		MarkdownDescription: "What configuration management runs on: the runners of the service «Ansible», the " +
			"instances of «Jenkins» and the servers of «Puppet» (the `instance` of the Jenkins and Puppet " +
			"resources)." + cmNeeds,
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "`cm`."},
			"ansible_runners": schema.ListNestedAttribute{Computed: true, NestedObject: member,
				MarkdownDescription: "The runners of the service «Ansible» (none — Ansible runs nowhere)."},
			"jenkins": schema.ListNestedAttribute{Computed: true, MarkdownDescription: "The instances of «Jenkins».",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"name": schema.StringAttribute{Computed: true, MarkdownDescription: "The instance."},
					"members": schema.ListNestedAttribute{Computed: true,
						MarkdownDescription: "Its controller and build agents.",
						NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
							"name": schema.StringAttribute{Computed: true, MarkdownDescription: "The VM."},
							"ip":   schema.StringAttribute{Computed: true, MarkdownDescription: "Its address."},
							"role": schema.StringAttribute{Computed: true,
								MarkdownDescription: "`controller` or `agent`."}}}}}}},
			"puppet": schema.ListNestedAttribute{Computed: true, MarkdownDescription: "The servers of «Puppet».",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"name":     schema.StringAttribute{Computed: true, MarkdownDescription: "The server."},
					"fqdn":     schema.StringAttribute{Computed: true, MarkdownDescription: "Its name for agents."},
					"endpoint": schema.StringAttribute{Computed: true, MarkdownDescription: "Its address."}}}},
		},
	}
}

func (d *cmInstancesDataSource) Configure(_ context.Context, req datasource.ConfigureRequest,
	resp *datasource.ConfigureResponse) {
	d.c = clientOf(req.ProviderData, &resp.Diagnostics)
}

type cmMember struct {
	Name string `json:"name"`
	IP   string `json:"ip"`
	Role string `json:"role"`
}

// members: the VMs as a list of objects; withRole — a Jenkins instance's, with their role.
func members(ms []cmMember, withRole bool, diags *diag.Diagnostics) attr.Value {
	typ := cmMemberType
	if withRole {
		typ = cmAgentType
	}
	out := make([]attr.Value, 0, len(ms))
	for _, m := range ms {
		v := map[string]attr.Value{"name": types.StringValue(m.Name), "ip": types.StringValue(m.IP)}
		if withRole {
			v["role"] = types.StringValue(m.Role)
		}
		out = append(out, types.ObjectValueMust(typ.AttrTypes, v))
	}
	l, dd := types.ListValue(typ, out)
	diags.Append(dd...)
	return l
}

func (d *cmInstancesDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	if d.c == nil {
		resp.Diagnostics.AddError("The provider is not configured", "Configure the provider «tulpar» first.")
		return
	}
	if err := d.c.Need(ctx, "cm"); err != nil {
		resp.Diagnostics.AddError("The site cannot do this", err.Error())
		return
	}
	var ansible struct {
		Runners []cmMember `json:"runners"`
	}
	var jenkins struct {
		Items []struct {
			Name    string     `json:"name"`
			Members []cmMember `json:"members"`
		} `json:"items"`
	}
	var puppet struct {
		Items []struct {
			Name     string `json:"name"`
			FQDN     string `json:"fqdn"`
			Endpoint string `json:"endpoint"`
		} `json:"items"`
	}
	for p, out := range map[string]any{"/cm/ansible": &ansible, "/cm/jenkins": &jenkins, "/cm/puppet": &puppet} {
		r, err := d.c.Do(ctx, client.Request{Path: p})
		if err == nil {
			err = r.JSON(out)
		}
		if err != nil {
			resp.Diagnostics.AddError("Cannot read "+p, err.Error())
			return
		}
	}
	js := make([]attr.Value, 0, len(jenkins.Items))
	for _, j := range jenkins.Items {
		js = append(js, types.ObjectValueMust(cmJenkinsType.AttrTypes, map[string]attr.Value{
			"name": types.StringValue(j.Name), "members": members(j.Members, true, &resp.Diagnostics)}))
	}
	ps := make([]attr.Value, 0, len(puppet.Items))
	for _, p := range puppet.Items {
		ps = append(ps, types.ObjectValueMust(cmPuppetType.AttrTypes, map[string]attr.Value{
			"name": types.StringValue(p.Name), "fqdn": types.StringValue(p.FQDN),
			"endpoint": types.StringValue(p.Endpoint)}))
	}
	jl, dj := types.ListValue(cmJenkinsType, js)
	pl, dp := types.ListValue(cmPuppetType, ps)
	resp.Diagnostics.Append(dj...)
	resp.Diagnostics.Append(dp...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), "cm")...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("ansible_runners"),
		members(ansible.Runners, false, &resp.Diagnostics))...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("jenkins"), jl)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("puppet"), pl)...)
}
