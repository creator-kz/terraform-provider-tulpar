// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/resource"
)

// typeNames is every resource's and data source's type name.
func typeNames(t *testing.T) (resources, dataSources []string) {
	t.Helper()
	ctx := context.Background()
	p := New("test")()
	for _, f := range p.Resources(ctx) {
		var resp resource.MetadataResponse
		f().Metadata(ctx, resource.MetadataRequest{ProviderTypeName: "tulpar"}, &resp)
		resources = append(resources, resp.TypeName)
	}
	for _, f := range p.DataSources(ctx) {
		var resp datasource.MetadataResponse
		f().Metadata(ctx, datasource.MetadataRequest{ProviderTypeName: "tulpar"}, &resp)
		dataSources = append(dataSources, resp.TypeName)
	}
	sort.Strings(resources)
	sort.Strings(dataSources)
	return resources, dataSources
}

func dirs(t *testing.T, path string) []string {
	t.Helper()
	entries, err := os.ReadDir(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	return out
}

// TestEveryResourceHasAnExampleAndImport: each resource has its example and its import, each data source its
// example — and no example names what the provider does not have.
func TestEveryResourceHasAnExampleAndImport(t *testing.T) {
	resources, dataSources := typeNames(t)
	if len(resources) != 70 || len(dataSources) != 28 { // 1.2.0: tulpar_k8s_delivery, tulpar_k8s_delivery_project
		t.Fatalf("%d resources, %d data sources: the examples are written for 70 and 28", len(resources), len(dataSources))
	}
	root := filepath.Join("..", "..", "examples")
	for _, name := range resources {
		tf, err := os.ReadFile(filepath.Join(root, "resources", name, "resource.tf"))
		if err != nil || !strings.Contains(string(tf), `resource "`+name+`"`) {
			t.Errorf("%s: no example of it in examples/resources/%s/resource.tf (%v)", name, name, err)
		}
		sh, err := os.ReadFile(filepath.Join(root, "resources", name, "import.sh"))
		if err != nil || !strings.Contains(string(sh), "terraform import "+name+".") {
			t.Errorf("%s: no import of it in examples/resources/%s/import.sh (%v)", name, name, err)
		}
	}
	for _, name := range dataSources {
		tf, err := os.ReadFile(filepath.Join(root, "data-sources", name, "data-source.tf"))
		if err != nil || !strings.Contains(string(tf), `data "`+name+`"`) {
			t.Errorf("%s: no example of it in examples/data-sources/%s/data-source.tf (%v)", name, name, err)
		}
	}
	for kind, known := range map[string][]string{"resources": resources, "data-sources": dataSources} {
		for _, d := range dirs(t, filepath.Join(root, kind)) {
			if i := sort.SearchStrings(known, d); i == len(known) || known[i] != d {
				t.Errorf("examples/%s/%s: the provider has no %s", kind, d, d)
			}
		}
	}
}

// copyTree copies the files of src under dst.
func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestDocsAreGenerated: docs/ is what tfplugindocs makes of the schemas, the examples and the templates now (a
// change of a description or an example without `make docs` fails). Needs tfplugindocs (TFPLUGINDOCS or PATH) and
// Terraform (PATH or TF_ACC_TERRAFORM_PATH); without them it is skipped — `make docs-check` runs it in CI.
func TestDocsAreGenerated(t *testing.T) {
	tool := os.Getenv("TFPLUGINDOCS")
	if tool == "" {
		var err error
		if tool, err = exec.LookPath("tfplugindocs"); err != nil {
			t.Skip("tfplugindocs is not installed")
		}
	}
	path := os.Getenv("PATH")
	if _, err := exec.LookPath("terraform"); err != nil {
		tf := os.Getenv("TF_ACC_TERRAFORM_PATH")
		if tf == "" {
			t.Skip("no Terraform for tfplugindocs: PATH or TF_ACC_TERRAFORM_PATH")
		}
		path = filepath.Dir(tf) + string(os.PathListSeparator) + path
	}
	repo := filepath.Join("..", "..")
	tmp := t.TempDir()
	for _, f := range []string{"go.mod", "go.sum", "main.go"} {
		b, err := os.ReadFile(filepath.Join(repo, f))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tmp, f), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range []string{"internal", "examples", "templates"} {
		copyTree(t, filepath.Join(repo, d), filepath.Join(tmp, d))
	}
	cmd := exec.Command(tool, "generate", "--provider-name", "tulpar", "--provider-dir", tmp)
	cmd.Env = append(os.Environ(), "PATH="+path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("tfplugindocs: %v\n%s", err, out)
	}
	want := map[string][]byte{}
	walk := func(root string, into map[string][]byte) {
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				rel, _ := filepath.Rel(root, p)
				into[rel], _ = os.ReadFile(p)
			}
			return nil
		})
	}
	walk(filepath.Join(tmp, "docs"), want)
	have := map[string][]byte{}
	walk(filepath.Join(repo, "docs"), have)
	for f, b := range want {
		if !bytes.Equal(have[f], b) {
			t.Errorf("docs/%s is not what `make docs` makes now", f)
		}
	}
	for f := range have {
		if _, ok := want[f]; !ok {
			t.Errorf("docs/%s: `make docs` no longer makes it", f)
		}
	}
}
