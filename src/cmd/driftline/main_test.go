package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const (
	oldSHA   = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	newSHA   = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	manifest = "version = 2\n[source]\nrepository = \"org/repo\"\nref = \"moving\"\n[files.g]\na = \"dir/a\"\nb = \"b\"\n"
	record   = ".driftline/applied.json"
	syncFile = ".driftline/sync.toml"
)

type initTransport struct {
	offline bool
}

func (tr initTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if tr.offline {
		panic("unexpected source access: " + req.URL.Path)
	}
	if req.URL.Path == "/repos/org/repo/commits/moving" {
		body := `{"sha":"` + oldSHA + `"}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	}
	return fixtureTransport{}.RoundTrip(req)
}

func TestInitCLI(t *testing.T) {
	if mode := os.Getenv("DRIFTLINE_INIT_TEST"); mode != "" {
		http.DefaultTransport = initTransport{offline: mode == "offline"}
		os.Args = os.Args[3:]
		main()
		os.Exit(0)
	}

	root := t.TempDir()
	path := filepath.Join(root, syncFile)
	mode := "fixture"
	run := func(code int, want string, args ...string) {
		t.Helper()
		prefix := []string{"-test.run=^TestInitCLI$", "--", "driftline", "init", "--target-dir", root}
		cmd := exec.Command(os.Args[0], append(prefix, args...)...)
		cmd.Env = append(os.Environ(), "DRIFTLINE_INIT_TEST="+mode, "GITHUB_TOKEN=")
		var out, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &stderr
		err := cmd.Run()
		outputOK := out.String() == want+"\n" && stderr.Len() == 0
		if code != 0 {
			outputOK = out.Len() == 0 && strings.Contains(stderr.String(), want)
		}
		if cmd.ProcessState.ExitCode() != code || !outputOK {
			t.Fatalf("init %v: %v, stdout %q, stderr %q", args, err, &out, &stderr)
		}
	}
	run(1, "verify the ref", "org/repo", "--ref", "unknown")
	run(0, "created Sync manifest .driftline/sync.toml from org/repo@"+oldSHA, "org/repo", "--ref", "moving")
	mode = "offline"
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	const unchanged = `no change: .driftline/sync.toml already initialized for org/repo (ref "moving")`
	run(0, unchanged, "org/repo", "--ref=moving")
	run(0, unchanged, "org/repo")
	run(1, "omit --ref", "org/repo", "--ref", "main", "--force")
	run(1, "use that repository", "org/other")
	run(1, "provide a branch", "org/repo", "--ref=")
	run(1, "owner/repo", "invalid")
	run(1, "owner/repo")
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("manifest changed: %q, %v", after, err)
	}
	if current, err := os.Stat(path); err != nil || !os.SameFile(info, current) || !info.ModTime().Equal(current.ModTime()) {
		t.Fatal("manifest rewritten")
	}
	if err := os.WriteFile(path, []byte("invalid["), 0644); err != nil {
		t.Fatal(err)
	}
	run(1, "repair .driftline/sync.toml", "org/repo")
	if err := os.Rename(path, path+".bak"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path+".bak", path); err != nil {
		t.Fatal(err)
	}
	run(1, "not a regular file", "org/repo")
}

type fixtureTransport struct{}

func (fixtureTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	sha := req.URL.Query().Get("ref")
	if sha != oldSHA && sha != newSHA {
		return nil, errors.New("unexpected ref")
	}
	files := map[string]string{
		".driftline/contract.toml": "version = 2\n[files.g]\na = {path=\"dir/a\",mode=\"managed\"}\nb = {path=\"b\",mode=\"managed\"}",
		"dir/a":                    "original", "b": "obsolete",
	}
	if sha == newSHA {
		files[".driftline/contract.toml"] = strings.Replace(files[".driftline/contract.toml"], "b = {path=\"b\"", "c = {path=\"c\"", 1)
		files["dir/a"] = "changed"
		files["c"] = "added"
	}
	data, ok := files[strings.TrimPrefix(req.URL.Path, "/repos/org/repo/contents/")]
	if !ok {
		return nil, errors.New("unknown path")
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data)), Header: http.Header{}}, nil
}

func TestPinnedCLI(t *testing.T) {
	if os.Getenv("DRIFTLINE_CLI_TEST") == "1" {
		http.DefaultTransport = fixtureTransport{}
		os.Args = os.Args[3:]
		main()
		os.Exit(0)
	}
	for _, scenario := range []string{"clean", "edit", "delete", "collision", "metadata", "manifest", "symlink", "parent", "bootstrap"} {
		t.Run(scenario, func(t *testing.T) {
			root := t.TempDir()
			path := func(name string) string { return filepath.Join(root, name) }
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			put := func(name, value string) {
				must(os.MkdirAll(filepath.Dir(path(name)), 0755))
				must(os.WriteFile(path(name), []byte(value), 0644))
			}
			read := func(name string) string { data, err := os.ReadFile(path(name)); must(err); return string(data) }
			run := func(command, sha, status string, code int, extra ...string) string {
				t.Helper()
				args := []string{"-test.run=^TestPinnedCLI$", "--", "driftline", command, "--target-dir", root, "--commit", sha}
				cmd := exec.Command(os.Args[0], append(args, extra...)...)
				cmd.Env = append(os.Environ(), "DRIFTLINE_CLI_TEST=1", "GITHUB_TOKEN=")
				var out, stderr bytes.Buffer
				cmd.Stdout = &out
				cmd.Stderr = &stderr
				err := cmd.Run()
				var reply struct{ Status string }
				if cmd.ProcessState.ExitCode() != code || json.Unmarshal(out.Bytes(), &reply) != nil || reply.Status != status || strings.Contains(out.String(), "original") {
					t.Fatalf("%v: %s %s", err, &out, &stderr)
				}
				return out.String()
			}
			put(syncFile, manifest)
			put("dir/a", "original")
			put("b", "obsolete")
			run("plan", oldSHA, "safe", 2)
			if _, err := os.Stat(path(record)); !os.IsNotExist(err) {
				t.Fatal("preview wrote record")
			}
			if scenario == "bootstrap" {
				run("update", newSHA, "held", 3)
				if read("b") != "obsolete" || read("dir/a") != "original" {
					t.Fatal("unsafe bootstrap")
				}
				return
			}
			run("update", oldSHA, "applied", 0)
			switch scenario {
			case "edit":
				put("b", "local")
			case "delete":
				must(os.Remove(path("dir/a")))
			case "collision":
				put("c", "local")
			case "metadata":
				put(record, "{}")
			case "manifest":
				put(syncFile, strings.Replace(manifest, "\"b\"", "\"other\"", 1))
			case "symlink":
				must(os.Remove(path("b")))
				must(os.Symlink("dir/a", path("b")))
			case "parent":
				must(os.Rename(path("dir"), path("other")))
				must(os.Symlink("other", path("dir")))
			case "clean":
				must(os.Link(path("dir/a"), path("alias")))
				run("plan", "abc", "error", 1)
				run("plan", strings.Repeat("c", 40), "error", 1)
				run("update", newSHA, "error", 1, "--force", "g.a")
				out := run("plan", newSHA, "safe", 2)
				for _, s := range []string{"add", "update", "remove"} {
					if !strings.Contains(out, "\"status\":\""+s+"\"") {
						t.Fatal(out)
					}
				}
				if read("dir/a") != "original" || read("b") != "obsolete" {
					t.Fatal("plan mutated target")
				}
				run("update", newSHA, "applied", 0)
				run("plan", newSHA, "unchanged", 0)
				run("update", newSHA, "unchanged", 0)
				if read("alias") != "original" || read("dir/a") != "changed" || read("c") != "added" || !strings.Contains(read(syncFile), "moving") || !strings.Contains(read(record), newSHA) {
					t.Fatal("bad apply")
				}
				if _, err := os.Stat(path("b")); !os.IsNotExist(err) {
					t.Fatal("stale target remains")
				}
				return
			}
			before := func() string {
				var s string
				for _, name := range []string{syncFile, record, "dir/a", "b", "c"} {
					data, err := os.ReadFile(path(name))
					if err == nil {
						s += name + string(data)
					}
				}
				return s
			}
			original := before()
			run("plan", newSHA, "held", 3)
			run("update", newSHA, "held", 3)
			if before() != original {
				t.Fatal("held update mutated target")
			}
		})
	}
}

type unavailableFileTransport struct{}

func (unavailableFileTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	switch req.URL.Path {
	case "/repos/org/repo/commits/moving":
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"sha":"` + oldSHA + `"}`))}, nil
	case "/repos/org/repo/contents/.driftline/contract.toml":
		contract := `version = 2
[files.g]
a = {path="dir/a",mode="managed"}
seed = {path="seed.txt",mode="template"}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(contract))}, nil
	default:
		return &http.Response{StatusCode: 503, Status: "503 Service Unavailable", Body: io.NopCloser(strings.NewReader("private-response"))}, nil
	}
}

func TestCLIFailureDiagnostics(t *testing.T) {
	if os.Getenv("DRIFTLINE_FAILURE_TEST") == "1" {
		http.DefaultTransport = unavailableFileTransport{}
		os.Args = os.Args[3:]
		main()
		os.Exit(0)
	}
	for _, tt := range []struct {
		command string
		args    []string
		want    string
	}{
		{"init", []string{"org/repo", "--ref", "moving"}, "read source template \"seed.txt\""},
		{"plan", []string{"--commit", oldSHA}, "read source file \"dir/a\""},
		{"update", nil, "inspect applied record: lstat"},
	} {
		t.Run(tt.command, func(t *testing.T) {
			root := t.TempDir()
			switch tt.command {
			case "plan":
				if err := os.Mkdir(filepath.Join(root, ".driftline"), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(root, syncFile), []byte(manifest), 0644); err != nil {
					t.Fatal(err)
				}
			case "update":
				if err := os.WriteFile(filepath.Join(root, ".driftline"), nil, 0644); err != nil {
					t.Fatal(err)
				}
			}
			args := []string{"-test.run=^TestCLIFailureDiagnostics$", "--", "driftline", tt.command, "--target-dir", root}
			cmd := exec.Command(os.Args[0], append(args, tt.args...)...)
			cmd.Env = append(os.Environ(), "DRIFTLINE_FAILURE_TEST=1", "GITHUB_TOKEN=private-token")
			var out, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &out, &stderr
			err := cmd.Run()
			if cmd.ProcessState.ExitCode() != 1 || !strings.Contains(stderr.String(), tt.want) || strings.Contains(stderr.String(), "private-") {
				t.Fatalf("%v: stderr %q", err, &stderr)
			}
			if tt.command != "update" && !strings.Contains(stderr.String(), "503 Service Unavailable") {
				t.Fatalf("missing HTTP status: %s", &stderr)
			}
			if tt.command == "plan" {
				var reply struct{ Status string }
				if json.Unmarshal(out.Bytes(), &reply) != nil || reply.Status != "error" || strings.Contains(out.String(), "private-") {
					t.Fatalf("unexpected JSON: %s", &out)
				}
			} else if out.Len() != 0 {
				t.Fatalf("unexpected stdout: %s", &out)
			}
		})
	}
}
