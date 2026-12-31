// Package identity validates opt-in Java application identity rules (#104).
package identity

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

const MaxBytes = 65536

type Method struct{ Owner, Name, Descriptor string }
type Rule struct {
	Name, Direction, Outcome string
	Scope, Optional          bool
	Methods                  []Method
	Rejected                 []string
	Paths                    map[string]string
}

var (
	nameRE   = regexp.MustCompile(`^[a-zA-Z0-9_$-]{1,80}$`)
	clsRE    = regexp.MustCompile(`^[a-zA-Z_$][a-zA-Z0-9_$]*(?:[.][a-zA-Z_$][a-zA-Z0-9_$]*)*$`)
	methodRE = regexp.MustCompile(`^[a-zA-Z_$][\w$]*$`)
	descRE   = regexp.MustCompile(`^[(](?:\[*(?:[BCDFIJSZ]|L[\w$/]+;))*[)](?:V|\[*(?:[BCDFIJSZ]|L[\w$/]+;))$`)
	typeRE   = regexp.MustCompile(`\[*(?:[BCDFIJSZ]|L[\w$/]+;)`)
	denied   = regexp.MustCompile(`(?i)password|passwd|secret|signature|nonce|token|credential|privatekey|authorization|cookie|apikey|sessionid|classloader`)
	nonAlpha = regexp.MustCompile(`[^a-zA-Z]`)
	rootRE   = regexp.MustCompile(`^(?:this|return|arg[0-9]{1,3})`)
	stepRE   = regexp.MustCompile(`^(?:[.]([a-zA-Z_$][\w$]*)([(][)])?|\["([a-zA-Z0-9_$.-]+)"\])`)
)

func validPath(key, expr string) bool {
	if key == "type" && strings.HasPrefix(expr, "\"") && strings.HasSuffix(expr, "\"") && len(expr) > 2 {
		return nameRE.MatchString(expr[1 : len(expr)-1])
	}
	root := rootRE.FindString(expr)
	if root == "" {
		return false
	}
	expr = expr[len(root):]
	for i := 0; expr != ""; i++ {
		m := stepRE.FindStringSubmatch(expr)
		if i >= 12 || m == nil {
			return false
		}
		name := m[1] + m[3]
		if denied.MatchString(nonAlpha.ReplaceAllString(name, "")) {
			return false
		}
		switch name {
		case "toString", "getClass", "wait", "notify", "notifyAll":
			return false
		}
		expr = expr[len(m[0]):]
	}
	return true
}

func (r *Rule) add(key, value string) bool {
	switch key {
	case "optional":
		if r.Optional || value != "" {
			return false
		}
		r.Optional = true
	case "direction":
		if r.Direction != "" || value != "in" && value != "out" {
			return false
		}
		r.Direction = value
	case "method":
		f := strings.Fields(value)
		if len(f) != 3 || !clsRE.MatchString(f[0]) || !descRE.MatchString(f[2]) {
			return false
		}
		if prefix, _, ok := strings.Cut(f[0], "."); ok {
			switch prefix {
			case "java", "javax", "sun", "jdk", "iormesh":
				return false
			}
		}
		if !methodRE.MatchString(f[1]) && (r.Scope || f[1] != "<init>" || !strings.HasSuffix(f[2], ")V")) {
			return false
		}
		r.Methods = append(r.Methods, Method{strings.ReplaceAll(f[0], ".", "/"), f[1], f[2]})
	case "outcome":
		if r.Scope || r.Outcome != "" || value != "claimed" && value != "sent" && value != "checked" {
			return false
		}
		r.Outcome = value
	case "rejected-on":
		if r.Scope || !clsRE.MatchString(value) {
			return false
		}
		r.Rejected = append(r.Rejected, value)
	case "type-map":
		if r.Scope || value == "" {
			return false
		}
		for _, pair := range strings.Fields(value) {
			a, b, _ := strings.Cut(pair, "=")
			if !nameRE.MatchString(a) || !nameRE.MatchString(b) || r.Paths["="+a] != "" {
				return false
			}
			r.Paths["="+a] = b
		}
	default:
		switch key {
		case "type", "user", "subject":
			if r.Scope {
				return false
			}
		case "http-method", "http-path", "socket", "local", "remote":
			if !r.Scope {
				return false
			}
		default:
			return false
		}
		if r.Paths[key] != "" || !validPath(key, value) {
			return false
		}
		r.Paths[key] = value
	}
	return true
}

func rootType(m Method, path string) string {
	root := rootRE.FindString(path)
	args, ret, _ := strings.Cut(m.Descriptor, ")")
	switch root {
	case "this":
		return "L" + m.Owner + ";"
	case "return":
		return ret
	}
	if i, err := strconv.Atoi(strings.TrimPrefix(root, "arg")); err == nil {
		types := typeRE.FindAllString(args, -1)
		if i < len(types) {
			return types[i]
		}
	}
	return ""
}

func (r Rule) valid(seen map[Method]bool) bool {
	if len(r.Methods) == 0 || r.Direction == "" {
		return false
	}
	if r.Scope {
		if (r.Paths["local"] == "") != (r.Paths["remote"] == "") || r.Paths["socket"] != "" && r.Paths["local"] != "" {
			return false
		}
	} else if r.Paths["type"] == "" || r.Outcome == "" || (r.Direction == "out") != (r.Outcome == "sent") || len(r.Rejected) > 0 && r.Outcome != "checked" {
		return false
	}
	for _, m := range r.Methods {
		if seen[m] {
			return false
		}
		seen[m] = true
		for key, p := range r.Paths {
			if key[0] == '=' || p[0] == '"' {
				continue
			}
			if typ := rootType(m, p); typ == "" || typ[0] != 'L' && typ[0] != '[' {
				return false
			}
		}
	}
	return true
}

// Parse never quotes potentially sensitive file contents in diagnostics.
func Parse(data []byte) ([]Rule, error) {
	if len(data) > MaxBytes || !utf8.Valid(data) {
		return nil, fmt.Errorf("identity rules must be UTF-8 and at most %d bytes", MaxBytes)
	}
	var rules []Rule
	names := map[string]bool{}
	version, scope := false, false
	for i, raw := range strings.Split(string(data), "\n") {
		line, _, _ := strings.Cut(raw, "#")
		text := strings.TrimSpace(line)
		if text == "" {
			continue
		}
		f := strings.Fields(text)
		key := f[0]
		value := strings.TrimSpace(text[len(key):])
		switch {
		case !version && text == "version 1":
			version = true
			continue
		case version && (raw[0] == ' ' || raw[0] == '\t'):
			if len(rules) > 0 && rules[len(rules)-1].add(key, value) {
				continue
			}
		case version && (key == "scope" || key == "observe") && nameRE.MatchString(value) && !names[value] && len(rules) < 128:
			scope = scope || key == "scope"
			names[value] = true
			rules = append(rules, Rule{Name: value, Scope: key == "scope", Paths: map[string]string{}})
			continue
		}
		return nil, fmt.Errorf("invalid identity rules at line %d", i+1)
	}
	if !scope {
		return nil, fmt.Errorf("identity rules need a scope")
	}
	seen := map[Method]bool{}
	for _, r := range rules {
		if !r.valid(seen) {
			return nil, fmt.Errorf("incomplete or conflicting identity rule %s", r.Name)
		}
		for key := range r.Paths {
			if key[0] == '=' {
				delete(r.Paths, key)
			}
		}
	}
	return rules, nil
}
