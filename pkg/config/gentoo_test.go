package config

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/invopop/jsonschema"
	validator "github.com/santhosh-tekuri/jsonschema/v5"

	"github.com/goreleaser/goreleaser/v2/internal/yaml"
)

func TestGentooSharedPolicyBridge(t *testing.T) {
	raw := `version: 2
project_name: test
gentoo_overlays:
- name: test
  license: MIT
  keywords: "~amd64"
  dodoc: [README.md]
  doins: [{src_id: default, src: file.conf, dst: /etc/test.conf}]
  skip_upload: true
  repository:
    owner: demo
    name: overlay
    token: '{{ .Env.GENTOO_TOKEN }}'
    pull_request: {enabled: true, draft: false}
`
	cfg, err := LoadReader(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	g := cfg.Gentoos[0]
	if g.Repository.Token != "{{ .Env.GENTOO_TOKEN }}" || g.SkipUpload != "true" || g.GentooOverlay.Repository.Owner != "" || len(g.Keywords) != 1 || g.Dodoc[0].Src != "README.md" || g.Doins[0].SrcID != "default" {
		t.Fatalf("shared policy or provider decode did not match expected values")
	}
	schemaBytes, err := json.Marshal(jsonschema.Reflect(&Project{}))
	if err != nil {
		t.Fatal(err)
	}
	schema, err := validator.CompileString("schema.json", string(schemaBytes))
	if err != nil {
		t.Fatal(err)
	}
	jsonBytes, err := json.Marshal(map[string]any{"gentoo_overlays": cfg.Gentoos})
	if err != nil {
		t.Fatal(err)
	}
	var document any
	if err = json.Unmarshal(jsonBytes, &document); err != nil {
		t.Fatal(err)
	}
	if err = schema.Validate(document); err != nil {
		t.Fatal(err)
	}
	var shorthand map[string]any
	if err := yaml.Unmarshal([]byte(raw), &shorthand); err != nil {
		t.Fatal(err)
	}
	if err := schema.Validate(shorthand); err != nil {
		t.Fatalf("schema rejects actual shorthand config: %v", err)
	}
	out, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	roundtrip, err := LoadReader(strings.NewReader(string(out)))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(roundtrip.Gentoos, cfg.Gentoos) {
		t.Fatal("configuration round trip did not preserve policy")
	}
	for _, raw := range []string{
		"version: 2\ngentoo_overlays: [{name: demo, license: MIT, invalid: 1}]",
		"version: 2\ngentoo_overlays: [{name: demo, license: MIT, repository: {invalid: true}}]",
		"version: 2\ngentoo_overlays: [{name: demo, license: MIT, name: duplicate}]",
	} {
		if _, err := LoadReader(strings.NewReader(raw)); err == nil {
			t.Fatal("accepted malformed Gentoo config")
		}
	}
}
