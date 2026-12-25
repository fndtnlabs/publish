// Package provider asks an AI command line for a Conventional Commit that summarizes a diff.
package provider

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json/jsontext"
	"fmt"
	"slices"
	"strings"

	"github.com/fndtnlabs/cli/process"
)

const fileMode = 0o600

type Request struct {
	Process process.Runner
	Name    string
	Model   string
	Diff    string
}

type provider struct {
	name  string
	model string
	ask   func(ctx context.Context, request *Request) ([]byte, error)
}

func providers() []provider {
	return []provider{claude(), codex(), gemini()}
}

func Default() string {
	return providers()[0].name
}

func Names() []string {
	names := make([]string, 0, len(providers()))
	for _, provider := range providers() {
		names = append(names, provider.name)
	}

	return names
}

func DefaultModels() []string {
	models := make([]string, 0, len(providers()))
	for _, provider := range providers() {
		models = append(models, provider.model)
	}

	return models
}

func Ask(ctx context.Context, request *Request) (Commit, error) {
	i := slices.Index(Names(), request.Name)
	if i < 0 {
		return Commit{}, fmt.Errorf("unsupported provider %q", request.Name)
	}

	chosen := providers()[i]

	response, err := chosen.ask(ctx, &Request{
		Process: request.Process,
		Name:    request.Name,
		Model:   cmp.Or(request.Model, chosen.model),
		Diff:    request.Diff,
	})
	if err != nil {
		return Commit{}, fmt.Errorf("%s: %w", request.Name, err)
	}

	commit, err := parse(response)
	if err != nil {
		return Commit{}, fmt.Errorf("%s: invalid commit message: %w", request.Name, err)
	}

	return commit, nil
}

func (r *Request) run(ctx context.Context, args ...string) ([]byte, error) {
	command := r.Process.Command(ctx, r.Name, args...)
	command.Stdin = strings.NewReader(r.Diff + "\n")

	out, err := command.Output()
	if err != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}

	return out, err
}

func isAbsent(value jsontext.Value) bool {
	text := string(bytes.TrimSpace(value))

	return text == "" || text == "null" || text == "false"
}
