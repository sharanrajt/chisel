package utils

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"text/template"
)

func toInt(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case float64:
		return int(x)
	case string:
		n, _ := strconv.Atoi(x)
		return n
	default:
		n, _ := strconv.Atoi(fmt.Sprintf("%v", v))
		return n
	}
}

var templateFuncs = template.FuncMap{
	"tojson": func(v any) (string, error) {
		b, err := json.Marshal(v)
		if err != nil {
			return "", err
		}
		return string(b), nil
	},
	"head": func(s string, n int) string {
		if n <= 0 || len(s) <= n {
			return s
		}
		return s[:n]
	},
	"tail": func(s string, n int) string {
		if n <= 0 || len(s) <= n {
			return s
		}
		return s[len(s)-n:]
	},
	"sub": func(a, b any) int {
		return toInt(a) - toInt(b)
	},
	"add": func(a, b any) int {
		return toInt(a) + toInt(b)
	},
	"mul": func(a, b any) int {
		return toInt(a) * toInt(b)
	},
	"div": func(a, b any) int {
		bv := toInt(b)
		if bv == 0 {
			return 0
		}
		return toInt(a) / bv
	},
	"int": toInt,
}

// RenderTemplate renders a Go text/template with missingkey=error (StrictUndefined behavior).
func RenderTemplate(tmplStr string, data map[string]any) (string, error) {
	tmpl, err := template.New("chisel").Funcs(templateFuncs).Option("missingkey=error").Parse(tmplStr)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return "", err
	}
	return buf.String(), nil
}
