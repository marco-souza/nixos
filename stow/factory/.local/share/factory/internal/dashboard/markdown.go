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
	"github.com/yuin/goldmark/renderer"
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

func (l links) Transform(doc *ast.Document, reader text.Reader, _ parser.Context) {
	var unlink []ast.Node // replaced after the walk, since replacing inside it breaks the iteration
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := n.(type) {
		case *ast.Link:
			if !safeHref(string(n.Destination)) {
				unlink = append(unlink, n)
				return ast.WalkContinue, nil
			}
			n.Destination = l.rewrite(n.Destination)
			if bytes.HasPrefix(n.Destination, []byte("http")) {
				n.SetAttributeString("target", []byte("_blank"))
				n.SetAttributeString("rel", []byte("noopener noreferrer"))
			}
		case *ast.AutoLink:
			if !safeHref(string(n.URL(reader.Source()))) || n.AutoLinkType == ast.AutoLinkEmail {
				unlink = append(unlink, n)
			}
		case *ast.Image:
			n.Destination = l.rewrite(n.Destination)
		}
		return ast.WalkContinue, nil
	})
	for _, n := range unlink {
		parent := n.Parent()
		if link, ok := n.(*ast.Link); ok {
			// The label stays, with no anchor around it.
			for c := link.FirstChild(); c != nil; c = link.FirstChild() {
				parent.InsertBefore(parent, n, c)
			}
		} else {
			parent.InsertBefore(parent, n, ast.NewString(n.(*ast.AutoLink).Label(reader.Source())))
		}
		parent.RemoveChild(parent, n)
	}
}

// safeHref reports whether a Markdown link destination may become an href:
// http(s) with a host, relative, `/path` or `#frag`. Control characters and
// `//host` (also `/\host`, `\host`, which browsers read the same way) leave
// the page unannounced, and other schemes (javascript:, data:) run code.
func safeHref(dest string) bool {
	if strings.ContainsFunc(dest, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return false
	}
	if len(dest) >= 2 && strings.ContainsRune(`/\`, rune(dest[0])) && strings.ContainsRune(`/\`, rune(dest[1])) {
		return false
	}
	if scheme.MatchString(dest) {
		rest, ok := strings.CutPrefix(strings.ToLower(dest), "https://")
		if !ok {
			rest, ok = strings.CutPrefix(strings.ToLower(dest), "http://")
		}
		return ok && rest != "" && rest[0] != '/' && !strings.Contains(dest, " ")
	}
	return true
}

// rawHTML shows raw HTML as the text it is.
type rawHTML struct{}

func (rawHTML) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(ast.KindRawHTML, func(w util.BufWriter, src []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			segs := n.(*ast.RawHTML).Segments
			for i := range segs.Len() {
				seg := segs.At(i)
				_, _ = w.Write(util.EscapeHTML(seg.Value(src)))
			}
		}
		return ast.WalkContinue, nil
	})
	reg.Register(ast.KindHTMLBlock, func(w util.BufWriter, src []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			b := n.(*ast.HTMLBlock)
			_, _ = w.WriteString("<p>")
			for i := range b.Lines().Len() {
				line := b.Lines().At(i)
				_, _ = w.Write(util.EscapeHTML(line.Value(src)))
			}
			if b.HasClosure() {
				_, _ = w.Write(util.EscapeHTML(b.ClosureLine.Value(src)))
			}
			_, _ = w.WriteString("</p>\n")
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

// render is src as HTML. Raw HTML is escaped, so it reads as text, and a
// link that isn't safe renders as its label (html.WithUnsafe is never set).
// rel is the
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
		// Goldmark runs the renderer with the highest priority value first,
		// so this beats the HTML renderer's 1000.
		goldmark.WithRendererOptions(renderer.WithNodeRenderers(util.Prioritized(rawHTML{}, 100))),
	)
	if err := m.Convert([]byte(src), &out); err != nil {
		return "", err
	}
	return template.HTML(out.String()), nil // #nosec G203 -- raw HTML is escaped and unsafe links render as text
}
