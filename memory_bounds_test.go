package main

import (
	"strings"
	"testing"
)

func TestRenderTextExtractionHTMLBoundsMemoryAndCleansUpPDFJS(t *testing.T) {
	allPagesHTML := renderTextExtractionHTML(nil)
	for _, token := range []string{
		"disableAutoFetch:true",
		"disableFontFace:true",
		"isOffscreenCanvasSupported:false",
		"maxImageSize:1",
		"page.cleanup()",
		"await pdf.cleanup()",
		"await pdf.destroy()",
		"const selected=null",
	} {
		if !strings.Contains(allPagesHTML, token) {
			t.Fatalf("expected text extraction HTML to contain %q, got %s", token, allPagesHTML)
		}
	}
	if strings.Contains(allPagesHTML, "getElementById('text')") {
		t.Fatalf("text extraction HTML must not duplicate full document text into DOM <pre>")
	}

	selectedHTML := renderTextExtractionHTML([]int{2, 7})
	if !strings.Contains(selectedHTML, "const selected=[2,7]") {
		t.Fatalf("expected selected page filter [2,7], got %s", selectedHTML)
	}
}

func TestRenderPageHTMLUsesRangeFetchAndCleansUp(t *testing.T) {
	html := renderPageHTML("3", "1.50")
	for _, token := range []string{
		"disableAutoFetch:true",
		"p.cleanup()",
		"await pdf.destroy()",
	} {
		if !strings.Contains(html, token) {
			t.Fatalf("expected render page HTML to contain %q, got %s", token, html)
		}
	}
}

func TestExtractPDFPageTextsForPagesSkipsBrowserOnEmptySelection(t *testing.T) {
	pages, total, err := extractPDFPageTextsForPages("/nonexistent-browser", "/nonexistent.pdf", []int{})
	if err != nil {
		t.Fatalf("expected nil error for empty selection, got %v", err)
	}
	if len(pages) != 0 || total != 0 {
		t.Fatalf("expected empty result, got len=%d total=%d", len(pages), total)
	}
}
