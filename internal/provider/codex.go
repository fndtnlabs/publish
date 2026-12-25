package provider

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/fndtnlabs/publish/internal/cleanup"
)

func codex() provider {
	return provider{name: "codex", model: "gpt-6-luna", ask: askCodex}
}

func askCodex(ctx context.Context, request *Request) (_ []byte, err error) {
	dir, err := os.MkdirTemp("", "publish-codex-")
	if err != nil {
		return nil, err
	}

	defer func() { err = cleanup.Join(err, os.RemoveAll(dir)) }()

	schemaPath := filepath.Join(dir, "schema.json")
	responsePath := filepath.Join(dir, "response.json")

	err = os.WriteFile(schemaPath, []byte(schema()+"\n"), fileMode)
	if err != nil {
		return nil, err
	}

	_, err = request.run(ctx,
		"exec",
		"--model", request.Model,
		"-c", "model_reasoning_effort=low",
		"--sandbox", "read-only",
		"--output-schema", schemaPath,
		"--output-last-message", responsePath,
		prompt,
	)
	if err != nil {
		return nil, err
	}

	//nolint:gosec // the provider writes this file in the folder made above
	response, err := os.ReadFile(responsePath)
	if err != nil {
		return nil, fmt.Errorf("returned no commit message: %w", err)
	}

	return response, nil
}
