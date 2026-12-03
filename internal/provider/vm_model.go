// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
)

// vmModel is tulpar_vm's state.
type vmModel struct {
	ID          types.String `tfsdk:"id"`
	Cluster     types.String `tfsdk:"cluster"`
	VMID        types.Int64  `tfsdk:"vmid"`
	Node        types.String `tfsdk:"node"`
	CurrentNode types.String `tfsdk:"current_node"`
	Name        types.String `tfsdk:"name"`
	Description types.String `tfsdk:"description"`
	Tags        types.Set    `tfsdk:"tags"`
	Pool        types.String `tfsdk:"pool"`
	FolderID    types.Int64  `tfsdk:"folder_id"`
	OnBoot      types.Bool   `tfsdk:"onboot"`
	Protection  types.Bool   `tfsdk:"protection"`
	Agent       types.Bool   `tfsdk:"agent"`
	OSType      types.String `tfsdk:"ostype"`
	CPU         types.String `tfsdk:"cpu"`
	Cores       types.Int64  `tfsdk:"cores"`
	Sockets     types.Int64  `tfsdk:"sockets"`
	Memory      types.Int64  `tfsdk:"memory"`
	Balloon     types.Int64  `tfsdk:"balloon"`
	Source      types.Object `tfsdk:"source"`
	Disk        types.List   `tfsdk:"disk"`
	Network     types.List   `tfsdk:"network"`
	CloudInit   types.Object `tfsdk:"cloud_init"`
	Started     types.Bool   `tfsdk:"started"`
}

type sourceModel struct {
	Clone types.Object `tfsdk:"clone"`
	Image types.Object `tfsdk:"image"`
	ISO   types.Object `tfsdk:"iso"`
}

type cloneModel struct {
	VMID    types.Int64  `tfsdk:"vmid"`
	Full    types.Bool   `tfsdk:"full"`
	Storage types.String `tfsdk:"storage"`
}

type imageModel struct {
	VolID   types.String `tfsdk:"volid"`
	Storage types.String `tfsdk:"storage"`
}

type isoModel struct {
	VolID   types.String `tfsdk:"volid"`
	Storage types.String `tfsdk:"storage"`
	SizeGiB types.Int64  `tfsdk:"size_gib"`
}

type diskModel struct {
	Interface types.String `tfsdk:"interface"`
	Storage   types.String `tfsdk:"storage"`
	SizeGiB   types.Int64  `tfsdk:"size_gib"`
}

type netModel struct {
	Bridge   types.String  `tfsdk:"bridge"`
	VLAN     types.Int64   `tfsdk:"vlan"`
	Model    types.String  `tfsdk:"model"`
	MAC      types.String  `tfsdk:"mac"`
	Firewall types.Bool    `tfsdk:"firewall"`
	MTU      types.Int64   `tfsdk:"mtu"`
	Rate     types.Float64 `tfsdk:"rate"`
	LinkDown types.Bool    `tfsdk:"link_down"`
}

type ciModel struct {
	User         types.String `tfsdk:"user"`
	SSHKeys      types.List   `tfsdk:"ssh_keys"`
	Password     types.String `tfsdk:"password"`
	IP           types.List   `tfsdk:"ip"`
	Nameserver   types.List   `tfsdk:"nameserver"`
	Searchdomain types.List   `tfsdk:"searchdomain"`
}

type ciIPModel struct {
	Address types.String `tfsdk:"address"`
	Gateway types.String `tfsdk:"gateway"`
}

var (
	diskTypes = map[string]attr.Type{"interface": types.StringType, "storage": types.StringType,
		"size_gib": types.Int64Type}
	netTypes = map[string]attr.Type{"bridge": types.StringType, "vlan": types.Int64Type, "model": types.StringType,
		"mac": types.StringType, "firewall": types.BoolType, "mtu": types.Int64Type, "rate": types.Float64Type,
		"link_down": types.BoolType}
	ciIPTypes = map[string]attr.Type{"address": types.StringType, "gateway": types.StringType}
	ciTypes   = map[string]attr.Type{"user": types.StringType, "ssh_keys": types.ListType{ElemType: types.StringType},
		"password": types.StringType, "ip": types.ListType{ElemType: types.ObjectType{AttrTypes: ciIPTypes}},
		"nameserver": types.ListType{ElemType: types.StringType}, "searchdomain": types.ListType{
			ElemType: types.StringType}}
)

var (
	diskKeyRE   = regexp.MustCompile(`^(scsi|virtio|sata)(\d+)$`)
	netKeyRE    = regexp.MustCompile(`^net(\d+)$`)
	folderTagRE = regexp.MustCompile(`^tulpar-folder-([1-9][0-9]{0,5})$`)
	sizeRE      = regexp.MustCompile(`(?:^|,)size=(\d+(?:\.\d+)?)([KMGT]?)(?:,|$)`)
)

// vmConfig is what GET …/config gives: EVI's configuration, its cloud-init in the shape PATCH takes, and where the
// guest is and its state now.
type vmConfig struct {
	Config    map[string]any `json:"config"`
	CloudInit *struct {
		Drive        bool             `json:"drive"`
		User         *string          `json:"user"`
		SSHKeys      *string          `json:"ssh_keys"`
		PasswordSet  bool             `json:"password_set"`
		IP           []map[string]any `json:"ip"`
		Nameserver   *string          `json:"nameserver"`
		Searchdomain *string          `json:"searchdomain"`
	} `json:"cloudinit"`
	Guest struct {
		Node     string  `json:"node"`
		Pool     *string `json:"pool"`
		Status   string  `json:"status"`
		Template bool    `json:"template"`
	} `json:"guest"`
}

func (c *vmConfig) str(key string) string { return asString(c.Config[key]) }

// description is the guest's notes without the line of the request that made it («Idempotency-Key: …»).
func description(notes string) string {
	lines := strings.Split(strings.TrimRight(notes, "\n"), "\n")
	if n := len(lines); n > 0 && strings.HasPrefix(lines[n-1], "Idempotency-Key: ") {
		lines = lines[:n-1]
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\n")
}

// tagsOf are the guest's tags without its folder's, and its folder.
func tagsOf(raw string) (tags []string, folder types.Int64) {
	folder = types.Int64Null()
	best := int64(0)
	for _, t := range strings.FieldsFunc(raw, func(r rune) bool { return r == ';' || r == ',' }) {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		if m := folderTagRE.FindStringSubmatch(t); m != nil {
			if id, _ := strconv.ParseInt(m[1], 10, 64); best == 0 || id < best {
				best = id
			}
			continue
		}
		tags = append(tags, t)
	}
	if best > 0 {
		folder = types.Int64Value(best)
	}
	return tags, folder
}

// on is EVI's flag: 1, "1", "enabled=1,…" (the agent).
func on(v any) bool {
	s := asString(v)
	if strings.Contains(s, "=") {
		for _, kv := range strings.Split(s, ",") {
			if k, val, _ := strings.Cut(kv, "="); k == "enabled" {
				return val == "1"
			}
		}
		return true // «type=virtio» alone: enabled
	}
	return s == "1" || s == "true"
}

// gib is a disk's size in GiB as the configuration says it («size=32G», «size=600M»), rounded up.
func gib(value string) int64 {
	m := sizeRE.FindStringSubmatch(value)
	if m == nil {
		return 0
	}
	n, _ := strconv.ParseFloat(m[1], 64)
	unit := map[string]float64{"": 1.0 / (1 << 30), "K": 1.0 / (1 << 20), "M": 1.0 / 1024, "G": 1, "T": 1024}[m[2]]
	return int64(math.Ceil(n*unit - 1e-9))
}

// disksOf are the configuration's disks (not its CD/DVD drives), in the order of order's interfaces, then the rest.
func disksOf(conf map[string]any, order []string) []diskModel {
	var keys []string
	for k, v := range conf {
		s := asString(v)
		if diskKeyRE.MatchString(k) && !strings.Contains(s, "media=cdrom") && !strings.HasPrefix(s, "none") {
			keys = append(keys, k)
		}
	}
	sortKeys(keys, order)
	out := []diskModel{}
	for _, k := range keys {
		s := asString(conf[k])
		vol, _, _ := strings.Cut(s, ",")
		store, _, _ := strings.Cut(vol, ":")
		out = append(out, diskModel{Interface: types.StringValue(k), Storage: types.StringValue(store),
			SizeGiB: types.Int64Value(gib(s))})
	}
	return out
}

// sortKeys orders keys as order has them first, then by bus and number.
func sortKeys(keys, order []string) {
	pos := map[string]int{}
	for i, k := range order {
		pos[k] = i
	}
	sort.Slice(keys, func(i, j int) bool {
		pi, iok := pos[keys[i]]
		pj, jok := pos[keys[j]]
		switch {
		case iok && jok:
			return pi < pj
		case iok != jok:
			return iok
		}
		bi, ni := splitKey(keys[i])
		bj, nj := splitKey(keys[j])
		if bi != bj {
			return bi < bj
		}
		return ni < nj
	})
}

func splitKey(k string) (string, int) {
	i := strings.IndexFunc(k, func(r rune) bool { return r >= '0' && r <= '9' })
	if i < 0 {
		return k, 0
	}
	n, _ := strconv.Atoi(k[i:])
	return k[:i], n
}

// netKeys are the configuration's adapters netN in the order of N.
func netKeys(conf map[string]any) []string {
	var keys []string
	for k := range conf {
		if netKeyRE.MatchString(k) {
			keys = append(keys, k)
		}
	}
	sortKeys(keys, nil)
	return keys
}

// netOf is an adapter of EVI's («virtio=BC:24:11:…,bridge=vmbr0,tag=100,firewall=1,…»).
func netOf(value string) netModel {
	n := netModel{VLAN: types.Int64Null(), MTU: types.Int64Null(), Rate: types.Float64Null(),
		Firewall: types.BoolValue(false), LinkDown: types.BoolValue(false), MAC: types.StringNull(),
		Bridge: types.StringNull(), Model: types.StringValue("virtio")}
	for i, part := range strings.Split(value, ",") {
		k, v, _ := strings.Cut(part, "=")
		if i == 0 && k != "bridge" {
			n.Model = types.StringValue(k)
			if v != "" {
				n.MAC = types.StringValue(strings.ToUpper(v))
			}
			continue
		}
		switch k {
		case "bridge":
			n.Bridge = types.StringValue(v)
		case "tag":
			n.VLAN = asInt64(v)
		case "mtu":
			n.MTU = asInt64(v)
		case "rate":
			if f, err := strconv.ParseFloat(v, 64); err == nil {
				n.Rate = types.Float64Value(f)
			}
		case "firewall":
			n.Firewall = types.BoolValue(v == "1")
		case "link_down":
			n.LinkDown = types.BoolValue(v == "1")
		}
	}
	return n
}

func listOfStrings(ctx context.Context, in []string, diags *diag.Diagnostics) types.List {
	if len(in) == 0 {
		return types.ListNull(types.StringType)
	}
	l, d := types.ListValueFrom(ctx, types.StringType, in)
	diags.Append(d...)
	return l
}

func objectOf(ctx context.Context, attrTypes map[string]attr.Type, v any, diags *diag.Diagnostics) types.Object {
	o, d := types.ObjectValueFrom(ctx, attrTypes, v)
	diags.Append(d...)
	return o
}

func listOfObjects(ctx context.Context, attrTypes map[string]attr.Type, v any, diags *diag.Diagnostics) types.List {
	l, d := types.ListValueFrom(ctx, types.ObjectType{AttrTypes: attrTypes}, v)
	diags.Append(d...)
	return l
}

// as reads an object into a model (null or unknown — false).
func as(ctx context.Context, o basetypes.ObjectValue, target any, diags *diag.Diagnostics) bool {
	if o.IsNull() || o.IsUnknown() {
		return false
	}
	diags.Append(o.As(ctx, target, basetypes.ObjectAsOptions{UnhandledNullAsEmpty: true,
		UnhandledUnknownAsEmpty: true})...)
	return !diags.HasError()
}

// fill puts what GET …/config gives into the model; was — the state before (the order of its disks, the cloud-init it
// manages, its password, which the API never gives back).
func (m *vmModel) fill(ctx context.Context, c *vmConfig, was vmModel, diags *diag.Diagnostics) {
	m.Name = types.StringValue(c.str("name"))
	if d := description(c.str("description")); d != "" {
		m.Description = types.StringValue(d)
	} else {
		m.Description = types.StringNull()
	}
	tags, folder := tagsOf(c.str("tags"))
	m.Tags, m.FolderID = setOrNull(ctx, tags, diags), folder
	m.Pool = types.StringNull()
	if c.Guest.Pool != nil && *c.Guest.Pool != "" {
		m.Pool = types.StringValue(*c.Guest.Pool)
	}
	m.CurrentNode = types.StringValue(c.Guest.Node)
	if m.Node.IsNull() || m.Node.IsUnknown() {
		m.Node = types.StringValue(c.Guest.Node)
	}
	m.Started = types.BoolValue(c.Guest.Status == "running")
	m.OnBoot, m.Protection = types.BoolValue(on(c.Config["onboot"])), types.BoolValue(on(c.Config["protection"]))
	m.Agent = types.BoolValue(on(c.Config["agent"]))
	m.OSType, m.CPU = strOrNull(c.str("ostype")), strOrNull(c.str("cpu"))
	m.Cores, m.Sockets, m.Memory = asInt64(c.Config["cores"]), asInt64(c.Config["sockets"]), asInt64(c.Config["memory"])
	m.Balloon = asInt64(c.Config["balloon"])
	if m.Cores.IsNull() {
		m.Cores = types.Int64Value(1) // EVI's defaults when the configuration says nothing
	}
	if m.Sockets.IsNull() {
		m.Sockets = types.Int64Value(1)
	}
	if m.Memory.IsNull() {
		m.Memory = types.Int64Value(512)
	}
	var order []string
	var wasDisks []diskModel
	if !was.Disk.IsNull() && !was.Disk.IsUnknown() {
		diags.Append(was.Disk.ElementsAs(ctx, &wasDisks, false)...)
		for _, d := range wasDisks {
			order = append(order, d.Interface.ValueString())
		}
	}
	m.Disk = listOfObjects(ctx, diskTypes, disksOf(c.Config, order), diags)
	nets := []netModel{}
	for _, k := range netKeys(c.Config) {
		nets = append(nets, netOf(c.str(k)))
	}
	m.Network = listOfObjects(ctx, netTypes, nets, diags)
	m.CloudInit = types.ObjectNull(ciTypes)
	if !was.CloudInit.IsNull() && c.CloudInit != nil { // only a cloud-init the configuration manages is read back
		m.CloudInit = objectOf(ctx, ciTypes, cloudInitOf(ctx, c, was, diags), diags)
	}
}

func cloudInitOf(ctx context.Context, c *vmConfig, was vmModel, diags *diag.Diagnostics) ciModel {
	ci := c.CloudInit
	out := ciModel{User: types.StringNull(), Password: types.StringNull()}
	if ci.User != nil && *ci.User != "" {
		out.User = types.StringValue(*ci.User)
	}
	var keys []string
	if ci.SSHKeys != nil {
		for _, k := range strings.Split(*ci.SSHKeys, "\n") {
			if k = strings.TrimSpace(k); k != "" {
				keys = append(keys, k)
			}
		}
	}
	out.SSHKeys = listOfStrings(ctx, keys, diags)
	var old ciModel
	if as(ctx, was.CloudInit, &old, diags) && ci.PasswordSet {
		out.Password = old.Password // write-only: the state keeps what was written
	}
	var ips []ciIPModel
	for _, ip := range ci.IP {
		e := ciIPModel{Address: types.StringNull(), Gateway: types.StringNull()}
		if ip != nil {
			e.Address, e.Gateway = strOrNull(asString(ip["address"])), strOrNull(asString(ip["gateway"]))
		}
		ips = append(ips, e)
	}
	for len(ips) > 0 && ips[len(ips)-1].Address.IsNull() { // the cards past the last address: none
		ips = ips[:len(ips)-1]
	}
	if len(ips) == 0 {
		out.IP = types.ListNull(types.ObjectType{AttrTypes: ciIPTypes})
	} else {
		out.IP = listOfObjects(ctx, ciIPTypes, ips, diags)
	}
	split := func(p *string) types.List {
		if p == nil {
			return types.ListNull(types.StringType)
		}
		return listOfStrings(ctx, strings.Fields(*p), diags)
	}
	out.Nameserver, out.Searchdomain = split(ci.Nameserver), split(ci.Searchdomain)
	return out
}
