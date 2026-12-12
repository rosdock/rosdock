package config

import (
	"fmt"
	"strings"
)

// Markers around the generated table in docs/configuration.md and docs/configuration.de.md.
const (
	DocsBegin = "<!-- BEGIN GENERATED: variables (go test ./internal/config -run TestDocs -update) -->"
	DocsEnd   = "<!-- END GENERATED: variables -->"
)

// RenderTable returns the Markdown table of all variables in the language lang ("en" or "de").
func RenderTable(lang string) string {
	de := lang == "de"
	var b strings.Builder
	if de {
		b.WriteString("| Variable | Programm | Standard | Werte | Geheimnis | Beschreibung |\n")
	} else {
		b.WriteString("| Variable | Program | Default | Values | Secret | Description |\n")
	}
	b.WriteString("|---|---|---|---|---|---|\n")
	for _, v := range vars {
		def := "–"
		if v.Default != "" {
			def = "`" + v.Default + "`"
		}
		secret := "–"
		if v.Secret {
			if de {
				secret = "ja, auch `" + v.Name + FileSuffix + "`"
			} else {
				secret = "yes, also `" + v.Name + FileSuffix + "`"
			}
		}
		desc := v.DescEN
		if de {
			desc = v.DescDE
		}
		if v.Required {
			if de {
				desc = "**Pflicht.** " + desc
			} else {
				desc = "**Required.** " + desc
			}
		}
		fmt.Fprintf(&b, "| `%s` | %s | %s | %s | %s | %s |\n",
			v.Name, programs(v.Programs), def, values(v, de), secret, escape(desc))
	}
	return b.String()
}

func programs(p Program) string {
	var out []string
	if p&Server != 0 {
		out = append(out, "server")
	}
	if p&Agent != 0 {
		out = append(out, "agent")
	}
	return strings.Join(out, ", ")
}

func values(v Var, de bool) string {
	switch v.Kind {
	case Int:
		return fmt.Sprintf("%d–%d", v.Min, v.Max)
	case Bool:
		return "`true`, `false`"
	case Enum:
		return "`" + strings.Join(v.Values, "`, `") + "`"
	case URL:
		return "`" + strings.Join(v.Schemes, "://…`, `") + "://…`"
	case CIDRList:
		if de {
			return "IP-Bereiche"
		}
		return "IP ranges"
	case Dir, File:
		if de {
			return "Pfad"
		}
		return "path"
	case URLList:
		if de {
			return "Liste von `" + strings.Join(v.Schemes, "://…`, `") + "://…`"
		}
		return "list of `" + strings.Join(v.Schemes, "://…`, `") + "://…`"
	}
	if de {
		return "Text"
	}
	return "text"
}

func escape(s string) string {
	return strings.ReplaceAll(s, "|", `\|`)
}
