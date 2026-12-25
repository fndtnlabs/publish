package provider

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
)

func claude() provider {
	return provider{name: "claude", model: "haiku", ask: askClaude}
}

func askClaude(ctx context.Context, request *Request) ([]byte, error) {
	out, err := request.run(ctx,
		"--safe-mode", "-p", prompt,
		"--model", request.Model,
		"--effort", "low",
		"--tools", "",
		"--output-format", "json",
		"--json-schema", schema(),
	)
	if err != nil {
		return nil, err
	}

	var envelope struct {
		IsError          bool           `json:"is_error"`
		StructuredOutput jsontext.Value `json:"structured_output"`
	}

	err = json.Unmarshal(out, &envelope)
	if err != nil || envelope.IsError || isAbsent(envelope.StructuredOutput) {
		return nil, errors.New("returned no commit message")
	}

	return envelope.StructuredOutput, nil
}
