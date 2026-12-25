package provider

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

const prompt = `Summarize this git diff as a single Conventional Commit.
- type: the conventional commit type.
- scope: the main file or module changed, such as auth.ts or cli;
  an empty string when the changes span unrelated areas.
- message: imperative mood, lowercase, no trailing period, at most 60 characters.
Use only the provided diff. Do not use tools or change files.`

const (
	scopePattern   = `^(?:[A-Za-z0-9@._][A-Za-z0-9@._/-]*)?$`
	messagePattern = `^\S(?:.*\S)?$`
)

var validScope = regexp.MustCompile(scopePattern)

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

func parse(response []byte) (Commit, error) {
	var fields struct {
		Type    *string `json:"type"`
		Scope   *string `json:"scope"`
		Message *string `json:"message"`
	}

	if err := json.Unmarshal(response, &fields); err != nil {
		return Commit{}, err
	}

	if fields.Type == nil || fields.Scope == nil || fields.Message == nil {
		return Commit{}, errors.New("type, scope or message is missing")
	}

	commit := Commit{Type: *fields.Type, Scope: *fields.Scope, Message: *fields.Message}

	return commit, commit.validate()
}

func (c Commit) validate() error {
	switch {
	case !slices.Contains(types(), c.Type):
		return fmt.Errorf("unknown commit type %q", c.Type)
	case c.Message == "":
		return errors.New("empty message")
	case strings.ContainsAny(c.Type+c.Scope+c.Message, "\r\n\u2028\u2029"):
		return errors.New("a field spans more than one line")
	case !validScope.MatchString(c.Scope):
		return fmt.Errorf("the scope is not a file or module name: %q", c.Scope)
	case strings.TrimFunc(c.Message, unicode.IsSpace) != c.Message:
		return fmt.Errorf("the message starts or ends with whitespace: %q", c.Message)
	default:
		return nil
	}
}
