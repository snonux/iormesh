package identity

import (
	"fmt"
	"io"
	"slices"
	"strings"
)

func (l library) find(owner string, seen map[string]bool, accept func(member) bool, method bool) string {
	if seen[owner] {
		return ""
	}
	seen[owner] = true
	c := l.classes[owner]
	items := c.fields
	if method {
		items = c.methods
	}
	for _, m := range items {
		if m.flags&8 == 0 && accept(m) {
			return m.desc
		}
	}
	for _, parent := range c.parents {
		if t := l.find(parent, seen, accept, method); t != "" {
			return t
		}
	}
	return ""
}
func (l library) subtype(name, want string, seen map[string]bool) bool {
	if name == want {
		return true
	}
	if seen[name] {
		return false
	}
	seen[name] = true
	for _, p := range l.classes[name].parents {
		if l.subtype(p, want, seen) {
			return true
		}
	}
	return false
}
func (l library) path(m Method, key, path string, static bool) bool {
	if path[0] == '"' {
		return true
	}
	root := rootRE.FindString(path)
	if root == "this" && static {
		return false
	}
	typ := rootType(m, path)
	for rest := path[len(root):]; rest != ""; {
		parts := stepRE.FindStringSubmatch(rest)
		rest = rest[len(parts[0]):]
		owner := strings.TrimSuffix(strings.TrimPrefix(typ, "L"), ";")
		if parts[3] != "" {
			return rest == "" && (l.subtype(owner, "java/util/Map", map[string]bool{}) || owner == "java/util/HashMap")
		}
		method := parts[2] != ""
		typ = l.find(owner, map[string]bool{}, func(v member) bool {
			return v.name == parts[1] && (!method || v.flags&1 != 0 && strings.HasPrefix(v.desc, "()"))
		}, method)
		if typ == "" {
			return false
		}
		typ = strings.TrimPrefix(typ, "()")
	}
	owner := strings.TrimSuffix(strings.TrimPrefix(typ, "L"), ";")
	switch key {
	case "socket":
		return l.subtype(owner, "java/net/Socket", map[string]bool{})
	case "local", "remote":
		return owner == "java/net/SocketAddress" || l.subtype(owner, "java/net/InetSocketAddress", map[string]bool{})
	default:
		return typ == "[B" || owner == "java/lang/String" || l.subtype(owner, "java/lang/Enum", map[string]bool{})
	}
}

func (l library) match(r Rule) (bool, string) {
	var details []string
	for _, m := range r.Methods {
		c, ok := l.classes[m.Owner]
		if !ok {
			continue
		}
		for _, v := range c.methods {
			if v.name != m.Name {
				continue
			}
			if v.desc != m.Descriptor {
				details = append(details, v.desc)
				continue
			}
			if v.flags&0x500 != 0 {
				details = append(details, "no method body")
				continue
			}
			valid := true
			for _, t := range typeRE.FindAllString(v.desc, -1) {
				obj := strings.TrimLeft(t, "[")
				if !strings.HasPrefix(obj, "L") || strings.HasPrefix(obj, "Ljava/") {
					continue
				}
				if _, exists := l.classes[obj[1:len(obj)-1]]; !exists {
					valid = false
					details = append(details, "missing dependency "+obj)
				}
			}
			for key, p := range r.Paths {
				if !l.path(m, key, p, v.flags&8 != 0) {
					valid = false
					details = append(details, "missing or incompatible "+key)
				}
			}
			if valid {
				return true, ""
			}
		}
	}
	if len(details) == 0 {
		return false, "class or method absent"
	}
	slices.Sort(details)
	return false, strings.Join(slices.Compact(details), ", ")
}

// Check prints a stable line per rule and returns an error on required gaps.
func Check(w io.Writer, rules []Rule, classpath string) error {
	l, err := readLibrary(classpath)
	if err != nil {
		return err
	}
	broken := 0
	for _, r := range rules {
		status := "fits"
		ok, why := l.match(r)
		if !ok {
			status = "not used here"
			if !r.Optional {
				status = "broken"
				broken++
			}
			why = " (" + why + ")"
		}
		if _, err := fmt.Fprintf(w, "%s: %s%s\n", r.Name, status, why); err != nil {
			return err
		}
	}
	if broken > 0 {
		return fmt.Errorf("%d broken identity rules", broken)
	}
	return nil
}
