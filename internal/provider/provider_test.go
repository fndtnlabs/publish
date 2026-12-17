package provider_test

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/fndtnlabs/publish/internal/provider"
)

const stub = `#!/bin/sh
printf '%s\n' "$@" > "$STUB_DIR/args"
cat > "$STUB_DIR/stdin"
[ -e "$STUB_DIR/fail" ] && exit 1
out=
while [ $# -gt 0 ]; do
  case $1 in
    --output-schema) cp "$2" "$STUB_DIR/schema"; shift ;;
    --policy) cp "$2" "$STUB_DIR/policy"; shift ;;
    --output-last-message) out=$2; shift ;;
  esac
  shift
done
if [ -n "$out" ]; then
  [ -e "$STUB_DIR/output" ] && cp "$STUB_DIR/output" "$out"
  echo progress
else
  cat "$STUB_DIR/output"
fi
`

const diff = "+export const sign = () => \"jwt\""

type stubbed struct {
	dir     string
	request *provider.Request
}

func newStub(t *testing.T, name, commit string) *stubbed {
	t.Helper()

	dir := t.TempDir()
	path := filepath.Join(dir, name)

	err := os.WriteFile(path, []byte(stub), 0o700)
	if err != nil {
		t.Fatal(err)
	}

	stubbed := &stubbed{
		dir: dir,
		request: &provider.Request{
			Name:   name,
			Path:   path,
			Diff:   diff,
			Env:    []string{"PATH=" + os.Getenv("PATH"), "STUB_DIR=" + dir},
			Stderr: io.Discard,
		},
	}
	stubbed.write(t, "output", envelope(t, name, commit))

	return stubbed
}

func envelope(t *testing.T, name, commit string) string {
	t.Helper()

	switch name {
	case claude:
		return `{"is_error":false,"structured_output":` + commit + `}`
	case gemini:
		response, err := json.Marshal(map[string]string{"response": commit})
		if err != nil {
			t.Fatal(err)
		}

		return string(response)
	default:
		return commit
	}
}

func (s *stubbed) write(t *testing.T, name, content string) {
	t.Helper()

	err := os.WriteFile(filepath.Join(s.dir, name), []byte(content), 0o600)
	if err != nil {
		t.Fatal(err)
	}
}

func (s *stubbed) read(t *testing.T, name string) string {
	t.Helper()

	content, err := os.ReadFile(filepath.Join(s.dir, name))
	if err != nil {
		t.Fatal(err)
	}

	return string(content)
}

func (s *stubbed) option(t *testing.T, name string) string {
	t.Helper()

	args := strings.Split(s.read(t, "args"), "\n")

	index := slices.Index(args, name)
	if index < 0 || index+1 >= len(args) {
		t.Fatalf("%s was not passed in %q", name, args)
	}

	return args[index+1]
}

func (s *stubbed) ask(t *testing.T) provider.Commit {
	t.Helper()

	commit, err := provider.Ask(t.Context(), s.request)
	if err != nil {
		t.Fatal(err)
	}

	return commit
}

func (s *stubbed) expectCall(t *testing.T, options map[string]string) {
	t.Helper()

	if got := s.read(t, "stdin"); got != diff+"\n" {
		t.Errorf("stdin = %q, want the diff", got)
	}

	for option, want := range options {
		if got := s.option(t, option); got != want {
			t.Errorf("%s = %q, want %q", option, got, want)
		}
	}
}

const (
	modelFlag = "--model"
	valid     = `{"type":"feat","scope":"auth.ts","message":"add jwt signing"}`
	claude    = "claude"
	codex     = "codex"
	gemini    = "gemini"
)

func TestAskReturnsTheCommit(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name    string
		model   string
		options map[string]string
	}{
		{name: claude, options: map[string]string{modelFlag: "haiku", "--effort": "low", "--tools": ""}},
		{name: claude, model: "custom model", options: map[string]string{modelFlag: "custom model"}},
		{
			name: codex,
			options: map[string]string{
				modelFlag:   "gpt-6-luna",
				"--sandbox": "read-only",
				"-c":        "model_reasoning_effort=low",
			},
		},
		{name: gemini, options: map[string]string{modelFlag: "flash-lite"}},
	} {
		t.Run(test.name+" "+test.model, func(t *testing.T) {
			t.Parallel()

			stubbed := newStub(t, test.name, valid)
			stubbed.request.Model = test.model

			if got := stubbed.ask(t).String(); got != "feat(auth.ts): add jwt signing" {
				t.Errorf("commit = %q", got)
			}

			stubbed.expectCall(t, test.options)
		})
	}
}

func TestAskKeepsTheProviderFromUsingTools(t *testing.T) {
	t.Parallel()

	claudeStub := newStub(t, claude, valid)
	claudeStub.ask(t)

	if !strings.Contains(claudeStub.read(t, "args"), "--safe-mode\n") {
		t.Errorf("claude args = %q, want --safe-mode", claudeStub.read(t, "args"))
	}

	codexStub := newStub(t, codex, valid)
	codexStub.ask(t)

	if !strings.Contains(codexStub.read(t, "schema"), `"required":["type","scope","message"]`) {
		t.Errorf("codex schema = %q", codexStub.read(t, "schema"))
	}

	geminiStub := newStub(t, gemini, valid)
	geminiStub.ask(t)

	if !strings.Contains(geminiStub.read(t, "policy"), "decision = \"deny\"") {
		t.Errorf("gemini policy = %q", geminiStub.read(t, "policy"))
	}
}

func TestAskRemovesItsTemporaryFiles(t *testing.T) {
	t.Parallel()

	for _, test := range []struct{ name, option string }{
		{name: codex, option: "--output-schema"},
		{name: gemini, option: "--policy"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			stubbed := newStub(t, test.name, valid)
			stubbed.ask(t)

			dir := filepath.Dir(stubbed.option(t, test.option))

			_, err := os.Stat(dir)
			if !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("%s still exists", dir)
			}
		})
	}
}

func TestAskRejectsInvalidMessages(t *testing.T) {
	t.Parallel()

	for _, response := range []string{
		`not json`,
		`{}`,
		`[]`,
		`{"type":"unknown","scope":"","message":"oops"}`,
		`{"type":"fix","scope":null,"message":"oops"}`,
		`{"type":"fix","scope":"","message":false}`,
		`{"type":"fix","scope":"","message":""}`,
		`{"type":"fix","scope":"","message":"first\nsecond"}`,
		`{"type":"fix","scope":"","message":"first"} {"type":"fix","scope":"","message":"second"}`,
		`{"type":"feat","scope":"\"\"","message":"add a parser"}`,
		`{"type":"feat","scope":"auth ts","message":"add jwt signing"}`,
		`{"type":"feat","scope":"auth(ts)","message":"add jwt signing"}`,
		`{"type":"feat","scope":"auth:","message":"add jwt signing"}`,
		`{"type":"feat","scope":"","message":" add jwt signing"}`,
		`{"type":"feat","scope":"","message":"add jwt signing "}`,
		`{"type":"feat","scope":"","message":"\u000badd jwt signing"}`,
		`{"type":"feat","scope":"","message":"add jwt signing\u00a0"}`,
		`{"type":"feat","scope":"","message":"add jwt\u2028signing"}`,
	} {
		for _, name := range provider.Names() {
			stubbed := newStub(t, name, response)

			commit, err := provider.Ask(t.Context(), stubbed.request)
			if err == nil || !strings.Contains(err.Error(), "commit message") {
				t.Errorf("%s answering %s: commit %q, error %v", name, response, commit, err)
			}
		}
	}
}

func TestAskAcceptsTheScopesReposUse(t *testing.T) {
	t.Parallel()

	for _, scope := range []string{"auth.ts", "internal/cli", ".github", "@fndtn/lint", "_internal"} {
		response := `{"type":"chore","scope":"` + scope + `","message":"tidy up"}`

		commit, err := provider.Ask(t.Context(), newStub(t, claude, response).request)
		if err != nil || commit.String() != "chore("+scope+"): tidy up" {
			t.Errorf("scope %q: commit %q, error %v", scope, commit, err)
		}
	}
}

type schemaProperty struct {
	Pattern string `json:"pattern"`
}

func TestAskGivesTheScopeRuleToTheProvider(t *testing.T) {
	t.Parallel()

	stubbed := newStub(t, codex, valid)
	stubbed.ask(t)

	var schema struct {
		Properties map[string]schemaProperty `json:"properties"`
	}

	err := json.Unmarshal([]byte(stubbed.read(t, "schema")), &schema)
	if err != nil {
		t.Fatal(err)
	}

	scope := schema.Properties["scope"].Pattern
	if pattern := regexp.MustCompile(scope); pattern.MatchString(`""`) ||
		!pattern.MatchString("internal/cli") {
		t.Errorf("scope pattern = %q", scope)
	}
}

func TestAskReportsAFailedProvider(t *testing.T) {
	t.Parallel()

	for _, name := range provider.Names() {
		stubbed := newStub(t, name, valid)
		stubbed.write(t, "fail", "")

		_, err := provider.Ask(t.Context(), stubbed.request)
		if err == nil || err.Error() != name+": run: exit status 1" {
			t.Errorf("%s: error %v, want %q", name, err, name+": run: exit status 1")
		}
	}
}

func TestAskRejectsAnswersWithoutAMessage(t *testing.T) {
	t.Parallel()

	for _, test := range []struct{ name, output string }{
		{name: claude, output: `{"is_error":true,"result":"oops"}`},
		{name: claude, output: `{"structured_output":null}`},
		{name: gemini, output: `{"response":"{}","error":{"message":"failed"}}`},
	} {
		stubbed := newStub(t, test.name, valid)
		stubbed.write(t, "output", test.output)

		_, err := provider.Ask(t.Context(), stubbed.request)
		if err == nil || err.Error() != test.name+": returned no commit message" {
			t.Errorf("%s answering %s: error %v", test.name, test.output, err)
		}
	}

	codexStub := newStub(t, codex, valid)

	err := os.Remove(filepath.Join(codexStub.dir, "output"))
	if err != nil {
		t.Fatal(err)
	}

	_, err = provider.Ask(t.Context(), codexStub.request)
	if err == nil || !strings.HasPrefix(err.Error(), "codex: returned no commit message: ") {
		t.Errorf("codex without a final message: error %v", err)
	}
}

func TestCommitLeavesOutAnEmptyScope(t *testing.T) {
	t.Parallel()

	commit := provider.Commit{Type: "chore", Message: "tidy up"}
	if got := commit.String(); got != "chore: tidy up" {
		t.Errorf("commit = %q", got)
	}
}
