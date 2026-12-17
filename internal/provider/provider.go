// Package provider asks an AI command line for a Conventional Commit that summarizes a diff.
package provider

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const prompt = `Summarize this git diff as a single Conventional Commit.
- type: the conventional commit type.
- scope: the main file or module changed, such as auth.ts or cli;
  an empty string when the changes span unrelated areas.
- message: imperative mood, lowercase, no trailing period, at most 60 characters.
Use only the provided diff. Do not use tools or change files.`

const geminiPolicy = `[[rule]]
toolName = "*"
decision = "deny"
priority = 999
`

const (
	fileMode  = 0o600
	waitDelay = 5 * time.Second

	scopePattern   = `^(?:[A-Za-z0-9@._][A-Za-z0-9@._/-]*)?$`
	messagePattern = `^\S(?:.*\S)?$`
)

var (
	errUnsupported    = errors.New("unsupported provider")
	errNoCommit       = errors.New("returned no commit message")
	errUnknownType    = errors.New("unknown commit type")
	errMissingField   = errors.New("type, scope or message is missing")
	errEmptyMessage   = errors.New("empty message")
	errMultilineField = errors.New("a field spans more than one line")
	errInvalidScope   = errors.New("the scope is not a file or module name")
	errPaddedMessage  = errors.New("the message starts or ends with whitespace")

	validScope = regexp.MustCompile(scopePattern)
)

type Commit struct {
	Type    string
	Scope   string
	Message string
}

func (c Commit) String() string {
	if c.Scope == "" {
		return c.Type + ": " + c.Message
	}

	return c.Type + "(" + c.Scope + "): " + c.Message
}

type Request struct {
	Name   string
	Path   string
	Model  string
	Diff   string
	Env    []string
	Stderr io.Writer
}

func Names() []string {
	return []string{"claude", "codex", "gemini"}
}

func Ask(ctx context.Context, request *Request) (Commit, error) {
	var (
		response []byte
		err      error
	)

	switch request.Name {
	case "claude":
		response, err = request.askClaude(ctx)
	case "codex":
		response, err = request.askCodex(ctx)
	case "gemini":
		response, err = request.askGemini(ctx)
	default:
		return Commit{}, fmt.Errorf("%w: %s", errUnsupported, request.Name)
	}

	if err != nil {
		return Commit{}, fmt.Errorf("%s: %w", request.Name, err)
	}

	commit, err := parse(response)
	if err != nil {
		return Commit{}, fmt.Errorf("%s: invalid commit message: %w", request.Name, err)
	}

	return commit, nil
}

func (r *Request) askClaude(ctx context.Context) ([]byte, error) {
	var stdout bytes.Buffer

	err := r.command(ctx, &stdout,
		"--safe-mode", "-p", prompt,
		"--model", r.model("haiku"),
		"--effort", "low",
		"--tools", "",
		"--output-format", "json",
		"--json-schema", schema(),
	).Run()
	if err != nil {
		return nil, fmt.Errorf("run: %w", err)
	}

	var envelope struct {
		IsError          bool           `json:"is_error"`
		StructuredOutput jsontext.Value `json:"structured_output"`
	}

	err = json.Unmarshal(stdout.Bytes(), &envelope)
	if err != nil || envelope.IsError || absent(envelope.StructuredOutput) {
		return nil, errNoCommit
	}

	return envelope.StructuredOutput, nil
}

func (r *Request) askCodex(ctx context.Context) ([]byte, error) {
	dir, err := os.MkdirTemp("", "publish-codex-")
	if err != nil {
		return nil, fmt.Errorf("create a temporary directory: %w", err)
	}

	defer func() { _ = os.RemoveAll(dir) }()

	schemaPath := filepath.Join(dir, "schema.json")
	responsePath := filepath.Join(dir, "response.json")

	err = os.WriteFile(schemaPath, []byte(schema()+"\n"), fileMode)
	if err != nil {
		return nil, fmt.Errorf("write the output schema: %w", err)
	}

	err = r.command(ctx, io.Discard,
		"exec",
		"--model", r.model("gpt-6-luna"),
		"-c", "model_reasoning_effort=low",
		"--sandbox", "read-only",
		"--output-schema", schemaPath,
		"--output-last-message", responsePath,
		prompt,
	).Run()
	if err != nil {
		return nil, fmt.Errorf("run: %w", err)
	}

	response, err := os.ReadFile(responsePath)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errNoCommit, err)
	}

	return response, nil
}

func (r *Request) askGemini(ctx context.Context) ([]byte, error) {
	dir, err := os.MkdirTemp("", "publish-gemini-")
	if err != nil {
		return nil, fmt.Errorf("create a temporary directory: %w", err)
	}

	defer func() { _ = os.RemoveAll(dir) }()

	policyPath := filepath.Join(dir, "policy.toml")

	err = os.WriteFile(policyPath, []byte(geminiPolicy), fileMode)
	if err != nil {
		return nil, fmt.Errorf("write the tool policy: %w", err)
	}

	var stdout bytes.Buffer

	err = r.command(
		ctx,
		&stdout,
		"-p",
		prompt+"\nReturn only JSON matching this schema, without markdown fences or other text:\n"+schema(),
		"--model",
		r.model("flash-lite"),
		"--output-format",
		"json",
		"--policy",
		policyPath,
	).Run()
	if err != nil {
		return nil, fmt.Errorf("run: %w", err)
	}

	var envelope struct {
		Response *string        `json:"response"`
		Error    jsontext.Value `json:"error"`
	}

	err = json.Unmarshal(stdout.Bytes(), &envelope)
	if err != nil || envelope.Response == nil || !absent(envelope.Error) {
		return nil, errNoCommit
	}

	return []byte(*envelope.Response), nil
}

func (r *Request) command(ctx context.Context, stdout io.Writer, args ...string) *exec.Cmd {
	command := exec.CommandContext(ctx, r.Path, args...)
	command.Env = r.Env
	command.Stdin = strings.NewReader(r.Diff + "\n")
	command.Stdout = stdout
	command.Stderr = r.Stderr
	command.Cancel = func() error { return command.Process.Signal(os.Interrupt) }
	command.WaitDelay = waitDelay

	return command
}

func (r *Request) model(fallback string) string {
	if r.Model == "" {
		return fallback
	}

	return r.Model
}

func types() []string {
	return []string{
		"feat", "fix", "perf", "refactor", "docs", "test", "build", "ci", "style", "chore",
	}
}

func schema() string {
	return `{"type":"object","additionalProperties":false,"required":["type","scope","message"],` +
		`"properties":{"type":{"type":"string","enum":["` + strings.Join(types(), `","`) + `"]},` +
		`"scope":{"type":"string","pattern":` + strconv.Quote(scopePattern) + `},` +
		`"message":{"type":"string","minLength":1,"pattern":` + strconv.Quote(messagePattern) + `}}}`
}

func absent(value jsontext.Value) bool {
	text := string(bytes.TrimSpace(value))

	return text == "" || text == "null" || text == "false"
}

func parse(response []byte) (Commit, error) {
	var fields struct {
		Type    *string `json:"type"`
		Scope   *string `json:"scope"`
		Message *string `json:"message"`
	}

	err := json.Unmarshal(response, &fields)
	if err != nil {
		return Commit{}, fmt.Errorf("decode: %w", err)
	}

	if fields.Type == nil || fields.Scope == nil || fields.Message == nil {
		return Commit{}, errMissingField
	}

	if !slices.Contains(types(), *fields.Type) {
		return Commit{}, errUnknownType
	}

	if *fields.Message == "" {
		return Commit{}, errEmptyMessage
	}

	if strings.ContainsAny(*fields.Type+*fields.Scope+*fields.Message, "\r\n\u2028\u2029") {
		return Commit{}, errMultilineField
	}

	if !validScope.MatchString(*fields.Scope) {
		return Commit{}, fmt.Errorf("%w: %q", errInvalidScope, *fields.Scope)
	}

	if strings.TrimFunc(*fields.Message, unicode.IsSpace) != *fields.Message {
		return Commit{}, fmt.Errorf("%w: %q", errPaddedMessage, *fields.Message)
	}

	return Commit{Type: *fields.Type, Scope: *fields.Scope, Message: *fields.Message}, nil
}
