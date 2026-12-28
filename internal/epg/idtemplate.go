package epg

import (
	"bytes"
	"fmt"
	"strings"
	"text/template"
)

// DefaultIDTemplate produces IDs identical to epg2xml's default (e.g. "814574.naver").
const DefaultIDTemplate = "{{.ServiceID}}.{{.Provider | lower}}"

// IDTemplateData holds fields exposed to id_template rendering.
type IDTemplateData struct {
	ServiceID string
	Provider  string
	Name      string
	No        string
	Category  string
}

var idTemplateFuncs = template.FuncMap{
	"lower":   strings.ToLower,
	"upper":   strings.ToUpper,
	"trim":    strings.TrimSpace,
	"replace": strings.ReplaceAll,
}

// RenderIDTemplate evaluates a Go text/template for XMLTV channel ID generation.
func RenderIDTemplate(tmplStr string, data IDTemplateData) (string, error) {
	if strings.TrimSpace(tmplStr) == "" {
		tmplStr = DefaultIDTemplate
	}
	t, err := template.New("id").Option("missingkey=error").Funcs(idTemplateFuncs).Parse(tmplStr)
	if err != nil {
		return "", fmt.Errorf("parse id_template: %w", err)
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, data); err != nil {
		return "", fmt.Errorf("execute id_template: %w", err)
	}
	out := strings.TrimSpace(buf.String())
	if out == "" {
		return "", fmt.Errorf("id_template rendered empty string")
	}
	return out, nil
}

// ValidateIDTemplate validates template syntax and fields with sample data.
func ValidateIDTemplate(tmplStr string) error {
	_, err := RenderIDTemplate(tmplStr, IDTemplateData{
		ServiceID: "123",
		Provider:  "NAVER",
		Name:      "KBS1",
		No:        "9",
		Category:  "지상파",
	})
	return err
}
