package dashboard

import (
	"bytes"
	"html/template"
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// verdictTone is the color of the VERDICT/STATUS word that opens a handoff
// file.
var verdictTone = map[string]string{
	"PASS": "success", "APPROVE": "success", "READY": "success",
	"CHANGES": "warning", "REWORK": "warning", "ENV": "warning",
	"FAIL": "error", "BLOCKED": "error", "ESCALATE": "error", "ASK": "error",
}

var verdictLine = regexp.MustCompile(`^(?:VERDICT|STATUS):\s*([A-Z]+)`)

// links points relative links and images at the job's file endpoint and
// opens absolute ones in a new tab.
type links struct {
	id  string
	dir string
}

func (l links) Transform(doc *ast.Document, _ text.Reader, _ parser.Context) {
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := n.(type) {
		case *ast.Link:
			n.Destination = l.rewrite(n.Destination)
			if bytes.HasPrefix(n.Destination, []byte("http")) {
				n.SetAttributeString("target", []byte("_blank"))
				n.SetAttributeString("rel", []byte("noopener noreferrer"))
			}
		case *ast.Image:
			n.Destination = l.rewrite(n.Destination)
		}
		return ast.WalkContinue, nil
	})
}

var scheme = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)

func (l links) rewrite(dest []byte) []byte {
	d := string(dest)
	if d == "" || scheme.MatchString(d) || strings.HasPrefix(d, "#") || strings.HasPrefix(d, "/") || strings.HasPrefix(d, `\`) {
		return dest
	}
	target := path.Join(l.dir, d)
	return []byte("/jobs/" + url.PathEscape(l.id) + "/file?path=" + url.QueryEscape(target))
}

// render is src as HTML, with goldmark's safe defaults: raw HTML and
// dangerous URLs are dropped (html.WithUnsafe is never set). rel is the
// file's path in the job folder, so relative links resolve against it.
func render(id, rel, src string) (template.HTML, error) {
	var out bytes.Buffer
	if first, rest, _ := strings.Cut(src, "\n"); verdictLine.MatchString(first) {
		tone := verdictTone[verdictLine.FindStringSubmatch(first)[1]]
		if tone == "" {
			tone = "warning"
		}
		out.WriteString(`<div class="badge badge-soft badge-` + tone + ` mb-3 font-mono">` + template.HTMLEscapeString(strings.TrimSpace(first)) + `</div>`)
		src = rest
	}
	m := goldmark.New(
		goldmark.WithExtensions(extension.GFM),
		goldmark.WithParserOptions(parser.WithASTTransformers(
			util.Prioritized(links{id: id, dir: path.Dir(rel)}, 100),
		)),
	)
	if err := m.Convert([]byte(src), &out); err != nil {
		return "", err
	}
	return template.HTML(out.String()), nil // #nosec G203 -- goldmark without html.WithUnsafe escapes raw HTML
}
