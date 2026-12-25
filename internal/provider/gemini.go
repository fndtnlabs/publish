package provider

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"

	"github.com/fndtnlabs/publish/internal/cleanup"
)

const geminiPolicy = `[[rule]]
toolName = "*"
decision = "deny"
priority = 999
`

func gemini() provider {
	return provider{name: "gemini", model: "flash-lite", ask: askGemini}
}

func askGemini(ctx context.Context, request *Request) (_ []byte, err error) {
	dir, err := os.MkdirTemp("", "publish-gemini-")
	if err != nil {
		return nil, err
	}

	defer func() { err = cleanup.Join(err, os.RemoveAll(dir)) }()

	policyPath := filepath.Join(dir, "policy.toml")

	err = os.WriteFile(policyPath, []byte(geminiPolicy), fileMode)
	if err != nil {
		return nil, err
	}

	out, err := request.run(
		ctx,
		"-p",
		prompt+"\nReturn only JSON matching this schema, without markdown fences or other text:\n"+schema(),
		"--model",
		request.Model,
		"--output-format",
		"json",
		"--policy",
		policyPath,
	)
	if err != nil {
		return nil, err
	}

	var envelope struct {
		Response *string        `json:"response"`
		Error    jsontext.Value `json:"error"`
	}

	err = json.Unmarshal(out, &envelope)
	if err != nil || envelope.Response == nil || !isAbsent(envelope.Error) {
		return nil, errors.New("returned no commit message")
	}

	return []byte(*envelope.Response), nil
}
