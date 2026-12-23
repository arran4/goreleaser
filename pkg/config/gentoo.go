package config

import (
	"fmt"

	"github.com/invopop/jsonschema"

	policy "github.com/arran4/gentoo-overlay-publisher/config"
	"github.com/goreleaser/goreleaser/v2/internal/yaml"
	goyaml "go.yaml.in/yaml/v3"
)

// GentooOverlay uses the shared Gentoo policy, with GoReleaser owning the
// credentials and release-specific publication configuration.
type GentooOverlay struct {
	policy.GentooOverlay `yaml:"-" json:",inline"`
	GentooPublication    `yaml:",inline" json:",inline"`
}

type GentooPublication struct {
	Repository            RepoRef      `yaml:"repository,omitempty" json:"repository,omitempty"`
	CommitAuthor          CommitAuthor `yaml:"commit_author,omitempty" json:"commit_author,omitempty"`
	CommitMessageTemplate string       `yaml:"commit_msg_template,omitempty" json:"commit_msg_template,omitempty"`
	SkipUpload            string       `yaml:"skip_upload,omitempty" json:"skip_upload,omitempty" jsonschema:"oneof_type=string;boolean"`
}

// UnmarshalYAML bridges the two YAML packages without ever passing provider
// credentials or signing material into the shared package policy.
func (g *GentooOverlay) UnmarshalYAML(node *goyaml.Node) error {
	if node.Kind != goyaml.MappingNode {
		return fmt.Errorf("gentoo_overlays item must be a mapping")
	}
	pkgNode, pubNode := goyaml.Node{Kind: goyaml.MappingNode, Tag: "!!map"}, goyaml.Node{Kind: goyaml.MappingNode, Tag: "!!map"}
	seen := map[string]bool{}
	for i := 0; i < len(node.Content); i += 2 {
		key := node.Content[i]
		if key.Kind != goyaml.ScalarNode || key.Tag != "!!str" || seen[key.Value] {
			return fmt.Errorf("invalid or duplicate gentoo_overlays key at line %d", key.Line)
		}
		seen[key.Value] = true
		destination := &pkgNode
		switch key.Value {
		case "repository", "commit_author", "commit_msg_template", "skip_upload":
			destination = &pubNode
		}
		destination.Content = append(destination.Content, node.Content[i:i+2]...)
	}
	pubBytes, err := yaml.Marshal(&pubNode)
	if err != nil {
		return fmt.Errorf("invalid Gentoo publication mapping")
	}
	var pub GentooPublication
	if err := yaml.UnmarshalStrict(pubBytes, &pub); err != nil {
		return fmt.Errorf("invalid Gentoo publication field or value")
	}
	root := goyaml.Node{Kind: goyaml.MappingNode, Tag: "!!map", Content: []*goyaml.Node{
		{Kind: goyaml.ScalarNode, Tag: "!!str", Value: "gentoo_overlays"},
		{Kind: goyaml.SequenceNode, Tag: "!!seq", Content: []*goyaml.Node{&pkgNode}},
	}}
	data, err := yaml.Marshal(&root)
	if err != nil {
		return err
	}
	layer, err := policy.ParseGoReleaserStanza("GoReleaser", data)
	if err != nil {
		return err
	}
	g.GentooOverlay = layer.Document().Overlays[0]
	g.GentooPublication = pub
	return nil
}

// MarshalYAML emits the shared package policy and local publication fields
// back into the same flat configuration stanza.
func (g GentooOverlay) MarshalYAML() (any, error) {
	// Marshal each value independently so underlying shared custom YAML hooks
	// never need to receive GoReleaser provider values.
	pkg, err := yaml.Marshal(g.GentooOverlay)
	if err != nil {
		return nil, err
	}
	var result map[string]any
	if err = yaml.Unmarshal(pkg, &result); err != nil {
		return nil, err
	}
	pub, err := yaml.Marshal(g.GentooPublication)
	if err != nil {
		return nil, err
	}
	var fields map[string]any
	if err = yaml.Unmarshal(pub, &fields); err != nil {
		return nil, err
	}
	for k, v := range fields {
		result[k] = v
	}
	return result, nil
}

// JSONSchemaExtend describes the shared package policy's accepted shorthand
// as well as its full typed representation.
func (g GentooOverlay) JSONSchemaExtend(s *jsonschema.Schema) {
	s.Properties.Set("keywords", StringArray{}.JSONSchema())
	for _, name := range []string{"dobin", "doconfd", "dodoc", "doenvd", "doexe", "doheader", "doinitd", "doins", "doman", "dosbin", "dosym", "systemd"} {
		s.Properties.Set(name, &jsonschema.Schema{Type: "array", Items: &jsonschema.Schema{
			OneOf: []*jsonschema.Schema{{Type: "string"}, {Ref: "#/$defs/InstallItem"}},
		}})
	}
}
