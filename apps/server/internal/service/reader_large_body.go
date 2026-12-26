package service

import (
	"bytes"
	"errors"
	"html"
	"strings"
	"unicode/utf8"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	extensionAST "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/renderer"
	markdownHTML "github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

const (
	largeReaderBodyThreshold = 128 << 10
	largeReaderOutlineLimit  = 120
	largeReaderHeadingLimit  = 160
)

// ErrLargeReaderNeedsSSR leaves app-specific Markdown handling to the SSR worker.
var ErrLargeReaderNeedsSSR = errors.New("large reader body requires SSR")

var largeReaderMarkdown = goldmark.New(
	goldmark.WithExtensions(extension.GFM, extension.Footnote),
	goldmark.WithParserOptions(extension.WithLinkifyAllowedProtocols([]string{"http:", "https:"})),
	goldmark.WithRendererOptions(markdownHTML.WithHardWraps(), renderer.WithNodeRenderers(
		util.Prioritized(largeReaderCodeRenderer{}, 500),
	)),
)

type LargeReaderHeading struct {
	Level int    `json:"level"`
	Text  string `json:"text"`
}

func IsLargeReaderBody(source string) bool {
	return len(source) >= largeReaderBodyThreshold
}

// RenderLargeReaderBody renders the complete document with one Markdown parse.
// The source stays out of the page shell and code fences are rendered without token highlighting.
func RenderLargeReaderBody(content string, plainText bool) ([]byte, []LargeReaderHeading, error) {
	if plainText {
		return []byte("<span>" + html.EscapeString(content) + "</span>"), nil, nil
	}

	source := []byte(content)
	document := largeReaderMarkdown.Parser().Parse(text.NewReader(source))
	var outline []LargeReaderHeading
	var mathDelimiterSeen bool
	err := ast.Walk(document, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch node := node.(type) {
		case *ast.HTMLBlock, *ast.RawHTML:
			return ast.WalkStop, ErrLargeReaderNeedsSSR
		case *ast.FencedCodeBlock:
			if node.Info != nil {
				language, _, _ := bytes.Cut(node.Info.Value(source), []byte(" "))
				language, _, _ = bytes.Cut(language, []byte("\t"))
				if bytes.EqualFold(language, []byte("mermaid")) {
					return ast.WalkStop, ErrLargeReaderNeedsSSR
				}
			}
			return ast.WalkSkipChildren, nil
		case *ast.CodeBlock, *ast.CodeSpan:
			return ast.WalkSkipChildren, nil
		case *ast.Paragraph:
			mathDelimiterSeen = false
			if isLargeReaderTOC(node, source) {
				return ast.WalkStop, ErrLargeReaderNeedsSSR
			}
		case *ast.TextBlock, *extensionAST.TableCell:
			mathDelimiterSeen = false
		case *ast.Text:
			value := node.Value(source)
			if bytes.IndexByte(value, '$') < 0 {
				break
			}
			for index := 0; index < len(value); index++ {
				switch value[index] {
				case '\\':
					index++
				case '$':
					if mathDelimiterSeen {
						return ast.WalkStop, ErrLargeReaderNeedsSSR
					}
					mathDelimiterSeen = true
				}
			}
		case *ast.Link:
			if !isSafePreviewURL(string(util.URLEscape(node.Destination, true)), true) {
				node.Destination = nil
			}
		case *ast.AutoLink:
			if !isSafePreviewURL(string(util.URLEscape(node.URL(source), false)), true) {
				return ast.WalkStop, ErrLargeReaderNeedsSSR
			}
		case *ast.Image:
			if !isSafePreviewURL(string(util.URLEscape(node.Destination, true)), false) {
				node.Destination = nil
			}
			node.SetAttributeString("loading", []byte("lazy"))
			node.SetAttributeString("decoding", []byte("async"))
		case *ast.Heading:
			mathDelimiterSeen = false
			if len(outline) < largeReaderOutlineLimit {
				label := strings.TrimSpace(string(node.Text(source)))
				if label != "" {
					outline = append(outline, LargeReaderHeading{Level: node.Level, Text: limitLargeReaderHeading(label)})
				}
			}
		}
		return ast.WalkContinue, nil
	})
	if err != nil {
		return nil, nil, err
	}
	var output bytes.Buffer
	if err := largeReaderMarkdown.Renderer().Render(&output, source, document); err != nil {
		return nil, nil, err
	}
	return output.Bytes(), outline, nil
}

func isLargeReaderTOC(paragraph *ast.Paragraph, source []byte) bool {
	if paragraph.Lines().Len() != 1 {
		return false
	}
	line := paragraph.Lines().At(0)
	value := line.Value(source)
	if bytes.IndexByte(value, '[') < 0 && bytes.IndexByte(value, '&') < 0 {
		return false
	}
	visible := util.UnescapePunctuations(paragraph.BaseBlock.BaseNode.Text(source))
	visible = util.ResolveEntityNames(util.ResolveNumericReferences(visible))
	return bytes.EqualFold(bytes.TrimSpace(visible), []byte("[toc]"))
}

func limitLargeReaderHeading(label string) string {
	if len(label) <= largeReaderHeadingLimit {
		return label
	}
	end := largeReaderHeadingLimit
	for !utf8.RuneStart(label[end]) {
		end--
	}
	return label[:end] + "…"
}

type largeReaderCodeRenderer struct{}

func (largeReaderCodeRenderer) RegisterFuncs(registry renderer.NodeRendererFuncRegisterer) {
	registry.Register(ast.KindCodeBlock, renderLargeReaderCode)
	registry.Register(ast.KindFencedCodeBlock, renderLargeReaderCode)
}

func renderLargeReaderCode(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	_, _ = w.WriteString(`<div class="code-block-copy-shell"><button type="button" class="code-block-copy-button" data-code-copy-button="1" data-copy-state="idle" aria-label="复制代码"><span class="code-block-copy-button__label--idle">复制</span><span class="code-block-copy-button__label--success">复制成功</span></button><pre class="code-block-copy-shell__surface"><code data-code-copy-source="1">`)
	for i := 0; i < node.Lines().Len(); i++ {
		line := node.Lines().At(i)
		_, _ = w.Write(util.EscapeHTML(line.Value(source)))
	}
	_, _ = w.WriteString("</code></pre></div>\n")
	return ast.WalkContinue, nil
}
