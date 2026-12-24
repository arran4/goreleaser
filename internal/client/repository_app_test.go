package client

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/goreleaser/goreleaser/v2/pkg/config"
	"github.com/goreleaser/goreleaser/v2/pkg/context"
)

func TestGitHubAppPackageCommit(t *testing.T) {
	for _, tc := range []struct {
		name, previous string
		race           bool
	}{
		{"new branch", "", false}, {"existing branch", "base", false}, {"base race", "base", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			payload := []byte{0xff, 0x00, 0x01, 0x0a}
			if err := os.WriteFile(filepath.Join(dir, "new"), payload, 0o644); err != nil {
				t.Fatal(err)
			}
			mutations, commitCount, treeCount := 0, 0, 0
			cli, _ := githubTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				var body map[string]any
				if r.Method != "GET" {
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Fatal(err)
					}
				}
				switch {
				case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/git/commits/base"):
					fmt.Fprint(w, `{"sha":"base","tree":{"sha":"old-tree"}}`)
				case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/git/blobs"):
					if body["encoding"] != "base64" || body["content"] != base64.StdEncoding.EncodeToString(payload) {
						t.Fatal("blob bytes changed")
					}
					fmt.Fprint(w, `{"sha":"new-blob"}`)
				case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/git/trees"):
					treeCount++
					if body["base_tree"] != "old-tree" {
						t.Fatal("tree missing exact base")
					}
					entries := body["tree"].([]any)
					seen := map[string]any{}
					for _, item := range entries {
						x := item.(map[string]any)
						sha, present := x["sha"]
						if !present {
							t.Fatal("tree edit has no explicit SHA")
						}
						seen[x["path"].(string)] = sha
					}
					if len(seen) != 2 || seen["new"] != "new-blob" || seen["old"] != nil {
						t.Fatalf("incorrect complete tree edits: %v", seen)
					}
					fmt.Fprint(w, `{"sha":"new-tree"}`)
				case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/git/commits"):
					commitCount++
					if body["author"] != nil || body["committer"] != nil || body["tree"] != "new-tree" {
						t.Fatal("GitHub App identity or tree was overwritten")
					}
					parents := body["parents"].([]any)
					if len(parents) != 1 || parents[0] != "base" {
						t.Fatal("not a direct child of the exact base")
					}
					fmt.Fprint(w, `{"sha":"new-commit"}`)
				case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/git/refs"):
					mutations++
					if tc.previous != "" || body["ref"] != "refs/heads/review" || body["sha"] != "new-commit" {
						t.Fatal("wrong new branch operation")
					}
					fmt.Fprint(w, `{"ref":"refs/heads/review"}`)
				case r.Method == "PATCH" && strings.HasSuffix(r.URL.Path, "/git/refs/heads/review"):
					mutations++
					if tc.previous == "" || body["force"] != false || body["sha"] != "new-commit" {
						t.Fatal("wrong existing branch operation")
					}
					fmt.Fprint(w, `{"ref":"refs/heads/review"}`)
				default:
					t.Fatalf("unexpected provider request %s %s", r.Method, r.URL.Path)
				}
			})
			ctx := context.Wrap(t.Context(), config.Project{})
			checks := 0
			err := cli.commitAppPackage(ctx, Repo{Owner: "example", Name: "overlay", Branch: "review"}, "update", dir, "base", tc.previous, []string{"new", "old"}, func() error {
				checks++
				if tc.race {
					return errors.New("base changed")
				}
				return nil
			})
			if checks != 1 || commitCount != 1 || treeCount != 1 {
				t.Fatal("expected one checked atomic tree and commit")
			}
			if tc.race {
				if err == nil || mutations != 0 {
					t.Fatalf("race changed the branch: %v", err)
				}
				return
			}
			if err != nil || mutations != 1 {
				t.Fatalf("expected exactly one branch write: %v", err)
			}
		})
	}
}
