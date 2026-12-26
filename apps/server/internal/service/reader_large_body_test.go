package service

import (
	"errors"
	"strings"
	"testing"
)

func TestRenderLargeReaderBodyKeepsMarkdownExamplesAndAutolinks(t *testing.T) {
	source := strings.Join([]string{
		"# Examples",
		"",
		"See <https://example.org/guide>.",
		"",
		"Inline text can mention [TOC], a literal `$main$`, and price $5.",
		"",
		"```sh",
		"echo $HOME $PATH",
		"<span>example</span>",
		"[TOC]",
		"```",
	}, "\n")
	body, outline, err := RenderLargeReaderBody(source, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{
		`href="https://example.org/guide"`,
		`data-code-copy-button="1"`,
		`echo $HOME $PATH`,
		`&lt;span&gt;example&lt;/span&gt;`,
		`[TOC]`,
	} {
		if !strings.Contains(string(body), expected) {
			t.Fatalf("rendered Markdown did not contain %q: %s", expected, body)
		}
	}
	if len(outline) != 1 || outline[0] != (LargeReaderHeading{Level: 1, Text: "Examples"}) {
		t.Fatalf("expected the Examples heading in the outline, got %#v", outline)
	}
}

func TestRenderLargeReaderBodyDelegatesRichMarkdown(t *testing.T) {
	cases := map[string]string{
		"raw HTML":           "<table>\n</table>\n",
		"styled span":        `Text with <span style="color: red">a label</span>.`,
		"inline math":        "Here is $f(x) = x^2$.",
		"math with Markdown": "Here is $f(x) = *x*^2$.",
		"display math":       "$$\nx^2\n$$",
		"Mermaid":            "```mermaid\nflowchart TD\nA --> B\n```",
		"TOC marker":         "[TOC]",
		"formatted TOC":      "**[ToC]**",
	}
	for label, markdown := range cases {
		t.Run(label, func(t *testing.T) {
			if _, _, err := RenderLargeReaderBody(markdown, false); !errors.Is(err, ErrLargeReaderNeedsSSR) {
				t.Fatalf("expected standard SSR for %q, got %v", markdown, err)
			}
		})
	}
}

func TestRenderLargeReaderBodyUsesReaderURLPolicy(t *testing.T) {
	source := strings.Join([]string{
		"[guide](/docs/intro)",
		"[contact](mailto:team@example.org)",
		"[call](tel:+15550100100)",
		"[external transfer](ftp://example.org/guide)",
		"![preview](https://example.org/preview.png)",
		"![inline data](data:image/png;base64,aW1hZ2U=)",
	}, "\n\n")
	body, _, err := RenderLargeReaderBody(source, false)
	if err != nil {
		t.Fatal(err)
	}
	rendered := string(body)
	for _, expected := range []string{
		`href="/docs/intro"`,
		`href="mailto:team@example.org"`,
		`href="tel:+15550100100"`,
		`src="https://example.org/preview.png"`,
		`loading="lazy"`,
		`decoding="async"`,
	} {
		if !strings.Contains(rendered, expected) {
			t.Fatalf("rendered Markdown did not contain %q: %s", expected, rendered)
		}
	}
	for _, forbidden := range []string{`href="ftp:`, `src="data:`} {
		if strings.Contains(rendered, forbidden) {
			t.Fatalf("rendered Markdown contained disallowed URL %q: %s", forbidden, rendered)
		}
	}
}
