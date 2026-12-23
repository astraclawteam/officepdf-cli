package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pdfcpu/pdfcpu/pkg/api"
)

func TestCommandCombinedOutputWithinTimesOut(t *testing.T) {
	t.Setenv("OFFICEPDF_TIMEOUT_HELPER", "1")
	started := time.Now()
	_, err := commandCombinedOutputWithin(100*time.Millisecond, os.Args[0], "-test.run=^TestCommandTimeoutHelper$")
	if err == nil || !strings.Contains(err.Error(), "timed out after 100ms") {
		t.Fatalf("expected explicit timeout error, got %v", err)
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("timed command returned too slowly: %s", elapsed)
	}
}

func TestCommandTimeoutHelper(t *testing.T) {
	if os.Getenv("OFFICEPDF_TIMEOUT_HELPER") != "1" {
		t.Skip("helper process")
	}
	time.Sleep(5 * time.Second)
}

func TestInspectPNGRejectsSparseEdgeFragmentAsBlankLikePage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orphan-page.png")
	canvas := image.NewRGBA(image.Rect(0, 0, 1000, 700))
	for y := 0; y < 700; y++ {
		for x := 0; x < 1000; x++ {
			canvas.Set(x, y, color.White)
		}
	}
	for y := 18; y < 33; y++ {
		for x := 0; x < 1000; x++ {
			canvas.Set(x, y, color.RGBA{R: 235, G: 235, B: 235, A: 255})
		}
	}
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, canvas); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	inspection, err := inspectPNG(path, 2)
	if err != nil {
		t.Fatal(err)
	}
	if !inspection.Blank || !inspection.SparseEdgeFragment {
		t.Fatalf("expected sparse edge fragment to be rejected: %#v", inspection)
	}
}

func TestVisualAssetProcessingFindsFocusSafeAreaAndTrimsWhitespace(t *testing.T) {
	root := t.TempDir()
	input := filepath.Join(root, "product.png")
	output := filepath.Join(root, "normalized.png")
	canvas := image.NewNRGBA(image.Rect(0, 0, 400, 240))
	for y := 0; y < 240; y++ {
		for x := 0; x < 400; x++ {
			canvas.Set(x, y, color.White)
		}
	}
	for y := 40; y < 210; y++ {
		for x := 210; x < 370; x++ {
			canvas.Set(x, y, color.NRGBA{R: 30, G: 90, B: 150, A: 255})
		}
	}
	file, err := os.Create(input)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, canvas); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	analysis, normalized, err := analyzeVisualAsset(input, "product")
	if err != nil {
		t.Fatal(err)
	}
	if analysis.Subject != "product" || analysis.Orientation != "landscape" || analysis.Background != "light" {
		t.Fatalf("unexpected visual classification: %#v", analysis)
	}
	if analysis.FocalPoint.X <= 0.5 || len(analysis.TextSafeRegions) == 0 {
		t.Fatalf("expected a right-side focal subject and a usable text-safe region: %#v", analysis)
	}
	if !analysis.Quality.LowResolution || !slices.Contains(analysis.Quality.RiskCodes, "low_resolution") {
		t.Fatalf("small product image should produce an explicit resolution risk: %#v", analysis.Quality)
	}
	if normalized.Bounds().Dx() >= canvas.Bounds().Dx() || normalized.Bounds().Dy() >= canvas.Bounds().Dy() {
		t.Fatalf("expected safe whitespace trimming, got %v", normalized.Bounds())
	}
	if err := visualAssetProcessCommand([]string{input, "--out", output, "--role", "product"}); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(output); err != nil || info.Size() == 0 {
		t.Fatalf("normalized image was not written: %v", err)
	}
}

func TestVisualAssetProcessingPreservesAmbiguousMixedBackground(t *testing.T) {
	root := t.TempDir()
	input := filepath.Join(root, "mixed.png")
	canvas := image.NewNRGBA(image.Rect(0, 0, 120, 80))
	for y := 0; y < 80; y++ {
		for x := 0; x < 120; x++ {
			if (x+y)%2 == 0 {
				canvas.Set(x, y, color.Black)
			} else {
				canvas.Set(x, y, color.White)
			}
		}
	}
	file, err := os.Create(input)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, canvas); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	analysis, normalized, err := analyzeVisualAsset(input, "unknown")
	if err != nil {
		t.Fatal(err)
	}
	if analysis.Background != "mixed" || len(analysis.Operations) != 0 || normalized.Bounds() != canvas.Bounds() {
		t.Fatalf("ambiguous background must remain unchanged: analysis=%#v bounds=%v", analysis, normalized.Bounds())
	}
}

func TestVisualAssetVariantsPreserveInteriorLightAreasAndSelectLogoContrast(t *testing.T) {
	root := t.TempDir()
	input := filepath.Join(root, "logo.png")
	canvas := image.NewNRGBA(image.Rect(0, 0, 360, 240))
	for y := 0; y < 240; y++ {
		for x := 0; x < 360; x++ {
			canvas.Set(x, y, color.White)
		}
	}
	for y := 45; y < 195; y++ {
		for x := 70; x < 290; x++ {
			canvas.Set(x, y, color.NRGBA{R: 22, G: 91, B: 170, A: 255})
		}
	}
	// A legitimate white counter inside the mark must not be removed merely
	// because it is the same color as the edge-connected background.
	for y := 95; y < 145; y++ {
		for x := 150; x < 210; x++ {
			canvas.Set(x, y, color.White)
		}
	}
	file, err := os.Create(input)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, canvas); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	_ = file.Close()
	analysis, normalized, err := analyzeVisualAsset(input, "logo")
	if err != nil {
		t.Fatal(err)
	}
	cutout, available := alphaCutoutVisual(normalized, visualBackgroundReference(normalized), analysis.Background)
	if !available {
		t.Fatal("expected an edge-connected logo background to be removable")
	}
	center := color.NRGBAModel.Convert(cutout.At(cutout.Bounds().Dx()/2, cutout.Bounds().Dy()/2)).(color.NRGBA)
	if center.A == 0 {
		t.Fatal("interior white logo detail was incorrectly removed")
	}
	variants, onLight, onDark, err := generateVisualVariants(normalized, analysis, "logo", "both", filepath.Join(root, "variants"), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(variants) < 6 || onLight != "on-light" || onDark != "on-dark" {
		t.Fatalf("expected crop, cutout, and contrast variants: count=%d light=%q dark=%q", len(variants), onLight, onDark)
	}
	for _, variant := range variants {
		if variant.PixelWidth <= 0 || variant.PixelHeight <= 0 || !sha256Pattern.MatchString(variant.SHA256) {
			t.Fatalf("invalid generated variant: %#v", variant)
		}
	}
}

func TestScreenshotDarkVariantPreservesOpaquePixelsWithoutCutoutFringing(t *testing.T) {
	root := t.TempDir()
	source := image.NewNRGBA(image.Rect(0, 0, 120, 80))
	for y := 0; y < 80; y++ {
		for x := 0; x < 120; x++ {
			source.Set(x, y, color.NRGBA{R: 248, G: 249, B: 251, A: 255})
		}
	}
	for y := 20; y < 60; y++ {
		for x := 18; x < 102; x++ {
			source.Set(x, y, color.NRGBA{R: 32, G: 74, B: 145, A: 255})
		}
	}
	analysis := visualAssetAnalysis{Background: "light", FocalPoint: visualAssetPoint{X: 0.5, Y: 0.5}}
	variants, _, onDark, err := generateVisualVariants(source, analysis, "screenshot", "both", filepath.Join(root, "variants"), false)
	if err != nil {
		t.Fatal(err)
	}
	if onDark != "on-light" {
		t.Fatalf("expected the opaque screenshot variant to be reused on dark pages, got %q", onDark)
	}
	for _, variant := range variants {
		if variant.VariantID == "subject-transparent" {
			t.Fatal("screenshots must not use edge-background cutout variants")
		}
	}
	file, err := os.Open(filepath.Join(root, "variants", "on-light.png"))
	if err != nil {
		t.Fatal(err)
	}
	dark, _, err := image.Decode(file)
	_ = file.Close()
	if err != nil {
		t.Fatal(err)
	}
	for _, point := range []image.Point{{X: 0, Y: 0}, {X: 20, Y: 25}, {X: 60, Y: 40}} {
		want := color.NRGBAModel.Convert(source.At(point.X, point.Y)).(color.NRGBA)
		got := color.NRGBAModel.Convert(dark.At(point.X, point.Y)).(color.NRGBA)
		if got != want {
			t.Fatalf("opaque screenshot pixel changed at %v: got=%v want=%v", point, got, want)
		}
	}
}

func TestVisualAssetTemperatureChangeRequiresExplicitConfirmation(t *testing.T) {
	root := t.TempDir()
	input := filepath.Join(root, "photo.png")
	file, err := os.Create(input)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, image.NewNRGBA(image.Rect(0, 0, 64, 64))); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	_ = file.Close()
	err = visualAssetProcessCommand([]string{input, "--color-temperature", "warm"})
	if err == nil || !strings.Contains(err.Error(), "--confirmed-by-user") {
		t.Fatalf("appearance-changing processing must require confirmation: %v", err)
	}
}

func TestScreenshotFrameDetectionPeelsOnlyTheOuterFrame(t *testing.T) {
	canvas := image.NewNRGBA(image.Rect(0, 0, 360, 240))
	frame := color.NRGBA{R: 185, G: 190, B: 198, A: 255}
	for y := 0; y < 240; y++ {
		for x := 0; x < 360; x++ {
			canvas.Set(x, y, color.NRGBA{R: 245, G: 247, B: 250, A: 255})
		}
	}
	for x := 0; x < 360; x++ {
		canvas.Set(x, 0, frame)
		canvas.Set(x, 239, frame)
	}
	for y := 0; y < 240; y++ {
		canvas.Set(0, y, frame)
		canvas.Set(359, y, frame)
	}
	bounds, ok := detectScreenshotWindowBounds(canvas, canvas.Bounds(), frame)
	if !ok || bounds.Min.X != 1 || bounds.Min.Y != 1 || bounds.Max.X != 359 || bounds.Max.Y != 239 {
		t.Fatalf("expected one-pixel screenshot frame removal, got %v ok=%v", bounds, ok)
	}
}

func TestLogoContrastVariantSelectionUsesPageBackground(t *testing.T) {
	root := t.TempDir()
	asset := officeVisualAsset{
		Path: "logo.png", SHA256: strings.Repeat("a", 64), PreferredOnLight: "logo-light", PreferredOnDark: "logo-dark",
		Variants: []officeVisualAssetVariant{
			{VariantID: "logo-light", Path: "light.png", SHA256: strings.Repeat("b", 64), PixelWidth: 320, PixelHeight: 120},
			{VariantID: "logo-dark", Path: "dark.png", SHA256: strings.Repeat("c", 64), PixelWidth: 340, PixelHeight: 140},
		},
	}
	path, variantID, hash, width, height := resolveVisualAssetForBackground(root, asset, "dark")
	if variantID != "logo-dark" || hash != strings.Repeat("c", 64) || width != 340 || height != 140 || path != filepath.Join(root, "dark.png") {
		t.Fatalf("wrong dark-background logo selection: %q %q %q %d %d", path, variantID, hash, width, height)
	}
}

func TestVisualPlacementAspectDeviationBlocksStretching(t *testing.T) {
	if deviation := visualPlacementAspectDeviation("pptx", officeNormalizedRect{Width: 0.5, Height: 0.5}, 960, 540, 16.0/9); deviation > 0.001 {
		t.Fatalf("expected exact widescreen placement aspect, got %f", deviation)
	}
	if deviation := visualPlacementAspectDeviation("pptx", officeNormalizedRect{Width: 0.5, Height: 0.5}, 960, 540, 1); deviation < 0.7 {
		t.Fatalf("expected stretched square asset to fail, got %f", deviation)
	}
}

func TestVisualAssetReuseRequiresSameStableAssetInEachEditableDeliverable(t *testing.T) {
	root := t.TempDir()
	original := []byte("original-local-image")
	normalized := []byte("normalized-local-image")
	originalDigest := sha256.Sum256(original)
	normalizedDigest := sha256.Sum256(normalized)
	word := filepath.Join(root, "report.docx")
	presentation := filepath.Join(root, "briefing.pptx")
	writeMediaPackage := func(path, packagePath string, body []byte) {
		archive, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		writer := zip.NewWriter(archive)
		entry, err := writer.Create(packagePath)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write(body); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		if err := archive.Close(); err != nil {
			t.Fatal(err)
		}
	}
	writeMediaPackage(word, "word/media/image1.png", original)
	writeMediaPackage(presentation, "ppt/media/image1.png", normalized)
	assetID := "asset-company-product"
	project := officeProject{
		VisualAssets: []officeVisualAsset{{AssetID: assetID, SHA256: hex.EncodeToString(originalDigest[:]), NormalizedSHA256: hex.EncodeToString(normalizedDigest[:])}},
		Deliverables: []officeProjectDeliverable{{DeliverableID: "report", Format: "docx", Path: word}, {DeliverableID: "briefing", Format: "pptx", Path: presentation}},
		ContentVisualPlan: &officeContentVisualPlan{Layouts: []officeDeliverableLayout{
			{DeliverableID: "report", Blocks: []officeLayoutBlock{{AssetRefs: []string{assetID}}}},
			{DeliverableID: "briefing", Blocks: []officeLayoutBlock{{AssetRefs: []string{assetID}}}, Slides: []officePresentationSlide{{AssetRefs: []string{assetID}}}},
		}},
	}
	receipt, issues := inspectProjectVisualAssetReuse(project, root, root)
	if len(issues) != 0 {
		t.Fatalf("same stable asset should read back from both formats: %#v", issues)
	}
	if configured, _ := receipt["configured"].(bool); !configured {
		t.Fatalf("visual reuse receipt should be configured: %#v", receipt)
	}
	writeMediaPackage(presentation, "ppt/media/other.png", []byte("unrelated"))
	_, issues = inspectProjectVisualAssetReuse(project, root, root)
	if len(issues) != 1 || issues[0].Code != "quality.visual_asset_missing" || issues[0].DeliverableID != "briefing" {
		t.Fatalf("missing cross-format reuse must block the exact deliverable: %#v", issues)
	}
}

func TestInspectPNGFlagsSpreadsheetLikeContentUsingTooLittlePrintableArea(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sparse-dashboard.png")
	canvas := image.NewRGBA(image.Rect(0, 0, 1000, 1400))
	for y := 0; y < 1400; y++ {
		for x := 0; x < 1000; x++ {
			canvas.Set(x, y, color.White)
		}
	}
	for y := 100; y < 520; y++ {
		for x := 120; x < 880; x++ {
			if x%40 < 2 || y%32 < 2 {
				canvas.Set(x, y, color.RGBA{R: 40, G: 60, B: 80, A: 255})
			}
		}
	}
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, canvas); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	inspection, err := inspectPNG(path, 1)
	if err != nil {
		t.Fatal(err)
	}
	if inspection.Blank || !inspection.SparseLayout || inspection.ContentHeightRatio >= 0.55 {
		t.Fatalf("expected a nonblank but sparse printable layout: %#v", inspection)
	}
}

func TestInspectPNGDoesNotCountFlatColoredBackgroundAsSpreadsheetContent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sparse-colored-dashboard.png")
	canvas := image.NewRGBA(image.Rect(0, 0, 1000, 1400))
	background := color.RGBA{R: 232, G: 240, B: 248, A: 255}
	for y := 0; y < 1400; y++ {
		for x := 0; x < 1000; x++ {
			canvas.Set(x, y, background)
		}
	}
	for y := 90; y < 470; y++ {
		for x := 110; x < 890; x++ {
			if x%42 < 3 || y%34 < 3 {
				canvas.Set(x, y, color.RGBA{R: 34, G: 55, B: 78, A: 255})
			}
		}
	}
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, canvas); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	inspection, err := inspectPNG(path, 1)
	if err != nil {
		t.Fatal(err)
	}
	if inspection.Blank || !inspection.SparseLayout || inspection.ContentHeightRatio >= 0.55 {
		t.Fatalf("flat background must not hide a sparse printable layout: %#v", inspection)
	}
}

func TestInspectPNGFlagsDenseUpperLayoutWithUnusedLowerQuarter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "upper-heavy-dashboard.png")
	canvas := image.NewRGBA(image.Rect(0, 0, 1000, 1400))
	background := color.RGBA{R: 238, G: 243, B: 249, A: 255}
	for y := 0; y < 1400; y++ {
		for x := 0; x < 1000; x++ {
			canvas.Set(x, y, background)
		}
	}
	for y := 60; y < 930; y++ {
		for x := 70; x < 930; x++ {
			if x%14 < 6 || y%18 < 7 {
				canvas.Set(x, y, color.RGBA{R: 31, G: 58, B: 91, A: 255})
			}
		}
	}
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, canvas); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	inspection, err := inspectPNG(path, 1)
	if err != nil {
		t.Fatal(err)
	}
	if inspection.Blank || inspection.SparseLayout || !inspection.UnderusedLowerPage || inspection.BottomQuarterInkShare >= 0.02 {
		t.Fatalf("expected a dense but bottom-heavy-empty layout to be blocked: %#v", inspection)
	}
}

func TestInspectPNGFooterDoesNotHideUnusedLowerPage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "upper-heavy-with-footer.png")
	canvas := image.NewRGBA(image.Rect(0, 0, 1000, 1400))
	background := color.RGBA{R: 244, G: 247, B: 250, A: 255}
	for y := 0; y < 1400; y++ {
		for x := 0; x < 1000; x++ {
			canvas.Set(x, y, background)
		}
	}
	for y := 70; y < 900; y++ {
		for x := 70; x < 930; x++ {
			if x%15 < 7 || y%20 < 8 {
				canvas.Set(x, y, color.RGBA{R: 27, G: 55, B: 88, A: 255})
			}
		}
	}
	// Simulate a short page number/legal footer. It is intentionally isolated
	// from the body and must not count as lower-page content.
	for y := 1320; y < 1342; y++ {
		for x := 390; x < 610; x++ {
			if x%11 < 4 || y%8 < 3 {
				canvas.Set(x, y, color.RGBA{R: 80, G: 90, B: 105, A: 255})
			}
		}
	}
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, canvas); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	inspection, err := inspectPNG(path, 1)
	if err != nil {
		t.Fatal(err)
	}
	if inspection.Blank || inspection.SparseLayout || !inspection.UnderusedLowerPage || inspection.BottomQuarterInkShare >= 0.02 {
		t.Fatalf("isolated footer must not hide unused lower-page space: %#v", inspection)
	}
}

func TestMandatoryInternalOutputMetaPhrasesBlockProductAndAcceptanceWording(t *testing.T) {
	text := "完整交付方案\n完整交付数据看板\n交付说明\n打印范围：本页按 A4 横向展示。"
	matches := mandatoryInternalOutputMetaPhrases(text)
	for _, expected := range []string{"完整交付方案", "完整交付数据看板", "交付说明", "打印范围："} {
		if !slices.Contains(matches, expected) {
			t.Fatalf("expected %q to be blocked, got %#v", expected, matches)
		}
	}
	if got := mandatoryInternalOutputMetaPhrases("收入增长 12.3%，交付能力是下季度主要业务风险。"); len(got) != 0 {
		t.Fatalf("ordinary business language must remain valid: %#v", got)
	}
}

func TestOfficeExpressionArtifactsRejectsJoinedPunctuationMetricBreaksAndIsolatedPunctuation(t *testing.T) {
	issues := officeExpressionArtifacts("6个项目面临延期。，确认率提升至\n98%\n。")
	if len(issues) != 3 {
		t.Fatalf("expected punctuation, metric-break, and isolated-line findings, got %v", issues)
	}
	if got := officeExpressionArtifacts("6个项目面临延期。确认率提升至98%。"); len(got) != 0 {
		t.Fatalf("expected clean business wording to pass, got %v", got)
	}
}

func TestInspectPNGAllowsDeliberateFullWidthBrandBarAtTrim(t *testing.T) {
	path := filepath.Join(t.TempDir(), "brand-bar.png")
	canvas := image.NewRGBA(image.Rect(0, 0, 1000, 700))
	for y := 0; y < 700; y++ {
		for x := 0; x < 1000; x++ {
			canvas.Set(x, y, color.White)
		}
	}
	for y := 0; y < 24; y++ {
		for x := 0; x < 750; x++ {
			canvas.Set(x, y, color.RGBA{R: 25, G: 70, B: 140, A: 255})
		}
	}
	for y := 120; y < 540; y++ {
		for x := 100; x < 900; x++ {
			if x%45 < 3 || y%38 < 3 {
				canvas.Set(x, y, color.RGBA{R: 30, G: 45, B: 65, A: 255})
			}
		}
	}
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, canvas); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	inspection, err := inspectPNG(path, 1)
	if err != nil {
		t.Fatal(err)
	}
	if inspection.ContentTouchesEdge {
		t.Fatalf("a deliberate full-width brand bar must not be reported as clipping: %#v", inspection)
	}
}

func TestDualToneWatermarkUsesContrastingForegroundAndShadow(t *testing.T) {
	shadow, foreground := dualToneWatermarkDescriptions("c", "32", "0.55")
	if !strings.Contains(shadow, "off:1 -1") || !strings.Contains(shadow, "fillc:#000000") {
		t.Fatalf("expected a dark offset shadow, got %q", shadow)
	}
	if !strings.Contains(foreground, "fillc:#FFFFFF") || strings.Contains(foreground, "off:") {
		t.Fatalf("expected a centered light foreground, got %q", foreground)
	}
}

func TestCountsWordContentControlsAndPDFFormFields(t *testing.T) {
	docx := filepath.Join(t.TempDir(), "form.docx")
	file, err := os.Create(docx)
	if err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(file)
	entry, err := archive.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write([]byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:sdt><w:sdtPr/><w:sdtContent><w:p/></w:sdtContent></w:sdt><w:sdt><w:sdtPr/><w:sdtContent><w:p/></w:sdtContent></w:sdt></w:body></w:document>`)); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	count, err := countWordContentControls(docx)
	if err != nil || count != 2 {
		t.Fatalf("expected two Word content controls, got %d: %v", count, err)
	}
	form := map[string]any{"forms": []any{map[string]any{
		"textfield": []any{map[string]any{"page": float64(1), "name": "customer"}},
		"datefield": []any{map[string]any{"page": float64(1), "name": "signedAt"}},
	}}}
	if count := countNamedPDFFormFields(form); count != 2 {
		t.Fatalf("expected two PDF form fields, got %d", count)
	}
}

func TestCSVFormMultifillPreservesQuotedCommaValues(t *testing.T) {
	exported := []byte(`{
		"header":{"source":"customer-intake.pdf","version":"test","creation":"test"},
		"forms":[{"textfield":[
			{"pages":[1],"id":"7","name":"customer_name","value":"","multiline":false,"locked":false},
			{"pages":[1],"id":"13","name":"contract_amount","value":"","multiline":false,"locked":false}
		]}]
	}`)
	csvBody := "customer_name,contract_amount\nAlice Chen,\"CNY 128,000\"\nBob Li,\"CNY 256,000\"\n"
	conversion, err := convertCSVFormRecords(exported, bytes.NewBufferString(csvBody))
	if err != nil {
		t.Fatal(err)
	}
	if len(conversion.Records) != 2 {
		t.Fatalf("got %d records", len(conversion.Records))
	}
	stableAmount, err := stableFormFieldID("textfield", map[string]any{"name": "contract_amount", "pages": []any{float64(1)}})
	if err != nil {
		t.Fatal(err)
	}
	if got := conversion.Records[0].Values[stableAmount].Scalar; got != "CNY 128,000" {
		t.Fatalf("quoted CSV value was changed: %q", got)
	}
	readback, err := formReadbackValues(conversion.Payload)
	if err == nil || readback != nil {
		t.Fatal("multi-form payload must not be accepted as a single-output readback")
	}
	var payload struct {
		Forms []struct {
			TextFields []struct {
				Name  string `json:"name"`
				Value string `json:"value"`
			} `json:"textfield"`
		} `json:"forms"`
	}
	if err := json.Unmarshal(conversion.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if got := payload.Forms[0].TextFields[1].Value; got != "CNY 128,000" {
		t.Fatalf("safe JSON adapter changed the amount: %q", got)
	}
}

func TestCSVFormMultifillNormalizesISODateToFieldFormat(t *testing.T) {
	exported := []byte(`{
		"header":{"source":"intake.pdf"},
		"forms":[{"datefield":[{"pages":[1],"id":"9","name":"application_date","format":"dd.mm.yyyy","value":"","locked":false}]}]
	}`)
	conversion, err := convertCSVFormRecords(exported, bytes.NewBufferString("application_date\n2026-08-25\n2026-08-26T09:30:00Z\n"))
	if err != nil {
		t.Fatal(err)
	}
	stableDate, err := stableFormFieldID("datefield", map[string]any{"name": "application_date", "pages": []any{float64(1)}})
	if err != nil {
		t.Fatal(err)
	}
	if got := conversion.Records[0].Values[stableDate].Scalar; got != "25.08.2026" {
		t.Fatalf("ISO date was not normalized for the PDF field: %q", got)
	}
	if got := conversion.Records[1].Values[stableDate].Scalar; got != "26.08.2026" {
		t.Fatalf("RFC3339 date was not normalized for the PDF field: %q", got)
	}
}

func TestCSVFormMultifillRepairsAndReadsBackNarrowDateAppearance(t *testing.T) {
	root := t.TempDir()
	definition := filepath.Join(root, "date-form.json")
	template := filepath.Join(root, "date-form.pdf")
	data := filepath.Join(root, "records.csv")
	outDir := filepath.Join(root, "filled")
	if err := os.WriteFile(definition, []byte(`{
  "paper":"A4P",
  "dateFormat":"2/1/2006",
  "pages":{"1":{"content":{"datefield":[{
    "id":"application_date","pos":[100,700],"width":80,
    "format":"dd.mm.yyyy","align":"right",
    "font":{"name":"Courier","size":12}
  }]}}}
}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := api.CreateFile("", definition, template, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(data, []byte("application_date\n2026-08-25\n2026-08-26\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runFormOperation("form-multifill", []string{template, "--data", data, "--out-dir", outDir}); err != nil {
		t.Fatal(err)
	}
	outputs, err := filepath.Glob(filepath.Join(outDir, "*.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	if len(outputs) != 2 {
		t.Fatalf("expected two filled PDF records, got %d", len(outputs))
	}
	for index, output := range outputs {
		expected := map[string]string{"application_date": []string{"25.08.2026", "26.08.2026"}[index]}
		if err := verifyCSVDateAppearances(output, expected); err != nil {
			t.Fatalf("visible date readback failed for %s: %v", filepath.Base(output), err)
		}
	}
}

func TestCSVFormMultifillRejectsDateFieldThatCannotRenderFullValueReadably(t *testing.T) {
	root := t.TempDir()
	definition := filepath.Join(root, "date-form.json")
	template := filepath.Join(root, "date-form.pdf")
	data := filepath.Join(root, "records.csv")
	outDir := filepath.Join(root, "filled")
	if err := os.WriteFile(definition, []byte(`{
  "paper":"A4P",
  "dateFormat":"2/1/2006",
  "pages":{"1":{"content":{"datefield":[{
    "id":"application_date","pos":[100,700],"width":42,
    "format":"yyyy-mm-dd","align":"right",
    "font":{"name":"Courier","size":12}
  }]}}}
}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := api.CreateFile("", definition, template, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(data, []byte("application_date\n2026-08-26\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := runFormOperation("form-multifill", []string{template, "--data", data, "--out-dir", outDir})
	if err == nil || !strings.Contains(err.Error(), "too narrow") {
		t.Fatalf("unreadable date field must fail instead of clipping the year, got %v", err)
	}
}

func TestCSVFormMultifillRejectsUnknownOrVirtualFields(t *testing.T) {
	exported := []byte(`{"header":{},"forms":[{"textfield":[{"pages":[1],"id":"7","name":"customer_name","value":"","multiline":false,"locked":false}]}]}`)
	for _, csvBody := range []string{
		"missing\nvalue\n",
		"@img(page:1)\nlogo.png\n",
	} {
		if _, err := convertCSVFormRecords(exported, bytes.NewBufferString(csvBody)); err == nil {
			t.Fatalf("unsafe CSV schema was accepted: %s", csvBody)
		}
	}
}

func TestCSVFormOutputMatchingHonorsExplicitFileNamesAfterSorting(t *testing.T) {
	records := []csvFormRecord{
		{FileName: "z-last.pdf", Values: map[string]csvFormExpectedValue{"textfield:1": {Kind: "textfield", Scalar: "last"}}},
		{FileName: "a-first.pdf", Values: map[string]csvFormExpectedValue{"textfield:1": {Kind: "textfield", Scalar: "first"}}},
	}
	used := map[int]bool{}
	first, index, err := csvRecordForOutput(records, filepath.Join(t.TempDir(), "a-first.pdf"), 0, used)
	if err != nil {
		t.Fatal(err)
	}
	if index != 1 || first.Values["textfield:1"].Scalar != "first" {
		t.Fatalf("output was matched to the wrong CSV record: index=%d record=%#v", index, first)
	}
	used[index] = true
	last, index, err := csvRecordForOutput(records, filepath.Join(t.TempDir(), "z-last.pdf"), 1, used)
	if err != nil {
		t.Fatal(err)
	}
	if index != 0 || last.Values["textfield:1"].Scalar != "last" {
		t.Fatalf("output was matched to the wrong CSV record: index=%d record=%#v", index, last)
	}
}

func TestProjectCheckUsageSupportsIndependentOutputDirectory(t *testing.T) {
	usage := commandUsage("project-check")
	if !strings.Contains(usage, "--out-dir directory") {
		t.Fatalf("project-check does not advertise the execution output directory: %s", usage)
	}
}

func TestProjectCheckAcceptanceErrorDoesNotClaimACommit(t *testing.T) {
	err := (&officeProjectAcceptanceError{Operation: "project-check"}).Error()
	if strings.Contains(err, "committed") || !strings.Contains(err, "independent acceptance") {
		t.Fatalf("project-check error misstates mutation semantics: %s", err)
	}
}

func TestOfficePresentationGeometryDetectsOverflowAndOverlap(t *testing.T) {
	oldTitle := officeCLINode{Path: "/slide[1]/shape[1]", Type: "shape", Text: "订单覆盖10周，现有产能仅8周，需要立即补足2周交付能力", Format: map[string]any{
		"x": "1.2cm", "y": "0.7cm", "width": "31cm", "height": "1.4cm", "size": "34pt",
	}}
	oldSubtitle := officeCLINode{Path: "/slide[1]/shape[2]", Type: "shape", Text: "增长已经兑现，但交付能力未同步扩张", Format: map[string]any{
		"x": "1.2cm", "y": "2.0cm", "width": "31cm", "height": "1.2cm", "size": "20pt",
	}}
	if !officeTextLikelyOverflows(oldTitle, officeRect{X: 34, Y: 20, Width: 879, Height: 40}) {
		t.Fatal("long 34pt title in a one-line box must be classified as overflow")
	}
	if ratio := officeRectOverlapRatio(officeRect{X: 34, Y: 20, Width: 879, Height: 70}, officeRect{X: 34, Y: 60, Width: 879, Height: 50}); ratio < 0.5 {
		t.Fatalf("expected material title/subtitle overlap, got %.3f", ratio)
	}
	if intentionalOfficeOverlay(oldTitle, oldSubtitle) {
		t.Fatal("two text-bearing shapes must not be dismissed as an intentional overlay")
	}
	newTitle := oldTitle
	newTitle.Format = map[string]any{"x": "1.2cm", "y": "0.65cm", "width": "31cm", "height": "1.9cm", "size": "26pt"}
	if officeTextLikelyOverflows(newTitle, officeRect{X: 34, Y: 18, Width: 879, Height: 54}) {
		t.Fatal("fitted 26pt title must not be rejected")
	}
	autoFitted := oldTitle
	autoFitted.Format = map[string]any{"size": "34pt", "autoFit": "normal"}
	if officeTextLikelyOverflows(autoFitted, officeRect{X: 34, Y: 20, Width: 320, Height: 40}) {
		t.Fatal("PowerPoint normal autofit must not be reported as deterministic text overflow")
	}
}

func TestOfficeCLIPluginInfoAdvertisesPublicExporter(t *testing.T) {
	var manifest struct {
		Name       string         `json:"name"`
		Version    string         `json:"version"`
		Protocol   int            `json:"protocol"`
		Kinds      []string       `json:"kinds"`
		Extensions []string       `json:"extensions"`
		Supports   []string       `json:"supports"`
		Runtime    string         `json:"runtime"`
		Timeouts   map[string]any `json:"idle_timeout_seconds"`
	}
	if err := json.Unmarshal([]byte(officeCLIPluginInfo), &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.Name != "officepdf" || manifest.Version != version || manifest.Protocol != 1 || manifest.Runtime != "go" {
		t.Fatalf("unexpected plugin identity: %#v", manifest)
	}
	if strings.Join(manifest.Kinds, ",") != "exporter" || strings.Join(manifest.Extensions, ",") != ".pdf" {
		t.Fatalf("unexpected plugin capabilities: %#v", manifest)
	}
	wantSupports := "from:docx,from:xlsx,from:pptx"
	if strings.Join(manifest.Supports, ",") != wantSupports {
		t.Fatalf("got supports %v want %s", manifest.Supports, wantSupports)
	}
	if manifest.Timeouts["default"] != float64(120) {
		t.Fatalf("unexpected idle timeouts: %#v", manifest.Timeouts)
	}
}

func TestPreparePrintHTMLSupportsOfficeFormats(t *testing.T) {
	tests := []struct{ name, extension, html, marker string }{
		{"pptx", ".pptx", `<html><head><style>:root{--slide-design-w:960pt;--slide-design-h:540pt;}</style></head><body><div class="slide-container"></div></body></html>`, `@page { size: 960pt 540pt;`},
		{"docx", ".docx", `<html><head></head><body><div class="page" data-page="1" style="width:595.3pt;min-height:841.9pt;padding:72pt"></div></body></html>`, `@page { size: 595.3pt 841.9pt;`},
		{"xlsx", ".xlsx", `<html><head></head><body><div class="sheet-content active"></div></body></html>`, `table{width:100%!important;max-width:100%!important;`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "preview.html")
			if err := os.WriteFile(path, []byte(test.html), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := preparePrintHTML(path, test.extension); err != nil {
				t.Fatal(err)
			}
			updated, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(updated), test.marker) {
				t.Fatalf("missing %q in %s", test.marker, updated)
			}
		})
	}
}

func TestSelectedPageNumbersPreservesRequestedOrder(t *testing.T) {
	pages, err := selectedPageNumbers("3,1-2,3", 4)
	if err != nil {
		t.Fatal(err)
	}
	want := []int{3, 1, 2}
	if len(pages) != len(want) {
		t.Fatalf("got %v want %v", pages, want)
	}
	for index := range want {
		if pages[index] != want[index] {
			t.Fatalf("got %v want %v", pages, want)
		}
	}
}

func TestSelectedPageNumbersRejectsMissingPage(t *testing.T) {
	if _, err := selectedPageNumbers("99", 3); err == nil || !strings.Contains(err.Error(), "invalid page number") {
		t.Fatalf("expected an invalid page error, got %v", err)
	}
}

func TestStableFormFieldIdentityDoesNotDependOnPdfcpuNumericID(t *testing.T) {
	first := map[string]any{"id": "13", "name": "Customer.Amount", "pages": []any{float64(1)}}
	second := map[string]any{"id": "99", "name": "Customer.Amount", "pages": []any{float64(1)}}
	left, err := stableFormFieldID("textfield", first)
	if err != nil {
		t.Fatal(err)
	}
	right, err := stableFormFieldID("textfield", second)
	if err != nil {
		t.Fatal(err)
	}
	if left != right || !strings.HasPrefix(left, "field_") {
		t.Fatalf("stable IDs differ: %q vs %q", left, right)
	}
}

func TestStableFormFieldIdentitySurvivesTextToDateReclassification(t *testing.T) {
	field := map[string]any{"name": "exam_date", "pages": []any{float64(1)}}
	textID, err := stableFormFieldID("textfield", field)
	if err != nil {
		t.Fatal(err)
	}
	dateID, err := stableFormFieldID("datefield", field)
	if err != nil {
		t.Fatal(err)
	}
	if textID != dateID {
		t.Fatalf("stable ID changed when scalar field kind changed: %s != %s", textID, dateID)
	}
	if !scalarFormKindsCompatible("textfield", "datefield") {
		t.Fatal("text/date readback should be semantically compatible")
	}
}

func TestNormalizeSubmittedFormDataRebindsCurrentRuntimeID(t *testing.T) {
	current := []byte(`{"forms":[{"textfield":[{"id":"99","name":"Customer.Amount","pages":[1]}]}]}`)
	submitted := []byte(`{"forms":[{"textfield":[{"id":"13","name":"Customer.Amount","pages":[1],"value":"CNY 128,000"}]}]}`)
	body, err := normalizeSubmittedFormData(current, submitted)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"id":"99"`) || !strings.Contains(string(body), `"value":"CNY 128,000"`) {
		t.Fatalf("unexpected normalized data: %s", body)
	}
}

func TestNormalizeSubmittedFormDataAcceptsLegacyKindBasedStableID(t *testing.T) {
	current := []byte(`{"forms":[{"datefield":[{"id":"99","name":"exam_date","pages":[1],"format":"yyyy-mm-dd"}]}]}`)
	submitted := []byte(`{"forms":[{"textfield":[{"id":"13","stableId":"field_legacy_kind_hash","name":"exam_date","pages":[1],"value":"2026-08-25"}]}]}`)
	body, err := normalizeSubmittedFormData(current, submitted)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "field_legacy_kind_hash") || !strings.Contains(string(body), `"id":"99"`) {
		t.Fatalf("legacy stable identity was not rebound to the current field: %s", body)
	}
}

func TestUnembeddedBaseFontsAreNotMissingFontRisks(t *testing.T) {
	risks := unembeddedFontRisks([]fontInfo{{Name: "Helvetica", Embedded: false}, {Name: "Type3_5", Type: "Type3", Embedded: false}, {Name: "CustomSans", Embedded: false}, {Name: "ABCDEF+Embedded", Embedded: true}})
	if len(risks) != 1 || risks[0].Name != "CustomSans" {
		t.Fatalf("unexpected risks: %#v", risks)
	}
}

func TestHelpIsAvailableAtRootAndSubcommand(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"help", "batch-export"}, {"batch-export", "--help"}, {"check", "-h"}} {
		if err := run(args); err != nil {
			t.Fatalf("run(%v) returned error: %v", args, err)
		}
	}
}

func TestXLSXPercentageTokensFromHTML(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "preview.html")
	html := `<table><tr><td>普通数值 95.0</td><td><span>95.0&nbsp;%</span></td><td>-12.5%</td><td><span class="spill-text" style="max-width:400pt">长说明含3%–5%及13.96%</span></td></tr></table>`
	if err := os.WriteFile(path, []byte(html), 0o600); err != nil {
		t.Fatal(err)
	}
	tokens, err := xlsxPercentageTokensFromHTML(path, ".xlsx")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"-12.5%", "95.0%"}
	if len(tokens) != len(want) {
		t.Fatalf("got %v want %v", tokens, want)
	}
	for index := range want {
		if tokens[index] != want[index] {
			t.Fatalf("got %v want %v", tokens, want)
		}
	}
}

func TestXLSXPercentageTokensIgnoreOtherFormats(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preview.html")
	if err := os.WriteFile(path, []byte(`<td>95.0%</td>`), 0o600); err != nil {
		t.Fatal(err)
	}
	tokens, err := xlsxPercentageTokensFromHTML(path, ".docx")
	if err != nil {
		t.Fatal(err)
	}
	if len(tokens) != 0 {
		t.Fatalf("unexpected tokens: %v", tokens)
	}
}

func TestChangedPDFOutputsOnlyReturnsNewOrModifiedFiles(t *testing.T) {
	before := map[string]fileState{
		"unchanged.pdf": {Size: 10, ModifiedNS: 100},
		"modified.pdf":  {Size: 10, ModifiedNS: 100},
	}
	after := map[string]fileState{
		"unchanged.pdf": {Size: 10, ModifiedNS: 100},
		"modified.pdf":  {Size: 11, ModifiedNS: 101},
		"new.pdf":       {Size: 20, ModifiedNS: 200},
	}
	outputs := changedPDFOutputs(before, after)
	want := []string{"modified.pdf", "new.pdf"}
	if len(outputs) != len(want) {
		t.Fatalf("got %v want %v", outputs, want)
	}
	for index := range want {
		if outputs[index] != want[index] {
			t.Fatalf("got %v want %v", outputs, want)
		}
	}
}

func minimalOfficeProjectForTest() officeProject {
	return officeProject{
		SchemaVersion: 1,
		ProjectID:     "project-1",
		Title:         "测试交付包",
		Locale:        "zh-CN",
		Revision:      "1",
		Goal: officeProjectGoal{
			Instruction:               "生成可编辑报告并同步交付 PDF。",
			TargetFormats:             []string{"docx", "pdf"},
			NeedsCrossFileConsistency: true,
			PreserveBrand:             true,
		},
		Sources:   []officeProjectSource{{SourceID: "source-1", SHA256: strings.Repeat("1", 64), Format: "xlsx", Title: "数据"}},
		Facts:     []officeProjectFact{{FactID: "revenue", Key: "revenue", Value: json.RawMessage(`120`), Unit: "CNY", Authority: "source-1:Sheet1!B2", Provenance: "source-1", Confidence: 1}},
		Brand:     officeProjectBrand{ThemeID: "business-blue", Version: "1.0.0", Definition: "theme.json"},
		Templates: []officeProjectTemplate{{TemplateID: "report-template", Format: "docx", Path: "report-template.docx", SHA256: strings.Repeat("2", 64)}},
		Deliverables: []officeProjectDeliverable{
			{DeliverableID: "report", Format: "docx", Path: "report.docx", Purpose: "可编辑报告", SourceRefs: []string{"source-1"}, TemplateID: "report-template", RequiredChecks: []string{"editable_source_open"}},
			{DeliverableID: "report-pdf", Format: "pdf", Path: "report.pdf", Purpose: "分享版本", SourceRefs: []string{"source-1"}, DerivedFrom: "report", RequiredChecks: []string{"pdf_render_readback"}},
		},
		ConsistencyRules: []officeProjectRule{{RuleID: "revenue", FactID: "revenue", Kind: "currency", Authority: officeProjectEndpoint{DeliverableID: "report", Pattern: `收入[:：]\s*([0-9.]+)`}, Consumers: []officeProjectEndpoint{{DeliverableID: "report-pdf", Pattern: `收入[:：]\s*([0-9.]+)`}}, Severity: "error", Rationale: "收入一致"}},
		ExecutionOrder:   []string{"report", "report-pdf"},
		AcceptancePolicy: officeAcceptancePolicy{EditableSourceOpen: true, PDFRenderReadback: true, NoBlankPages: true, NoTextClipping: true, NoMissingFonts: true, CrossFileConsistency: true},
	}
}

func TestOfficeProjectValidationAcceptsSingleCanonicalModel(t *testing.T) {
	project := minimalOfficeProjectForTest()
	if err := validateOfficeProject(project); err != nil {
		t.Fatal(err)
	}
}

func TestOfficeProjectIntakePhaseValidatesWithoutPretendingItCanExecute(t *testing.T) {
	project := minimalOfficeProjectForTest()
	project.Goal.ProjectPhase = "intake"
	project.Templates = nil
	project.Deliverables[0].TemplateID = ""
	if err := validateOfficeProject(project); err != nil {
		t.Fatal(err)
	}
	project.Goal.ProjectPhase = "delivery"
	if err := validateOfficeProject(project); err == nil || !strings.Contains(err.Error(), "requires a template or baseline edit") {
		t.Fatalf("expected executable binding rejection, got %v", err)
	}
}

func contentVisualOfficeProjectForTest() officeProject {
	project := minimalOfficeProjectForTest()
	project.Sources[0].Sections = []officeProjectSection{{
		Heading: "月度摘要", Summary: "营业收入为 100。", Location: "sheet:经营汇总", Confidence: 1,
	}}
	project.Sources[0].Tables = []officeProjectTable{{
		Name: "经营汇总", Location: "sheet:经营汇总", Columns: []string{"指标", "数值"}, RowCount: 1,
		Summary: "营业收入 100。", Confidence: 1,
	}}
	one := 1
	project.Goal.MaterialBundleVersion = &one
	project.Goal.ContentVisualEngineVersion = &one
	project.Goal.QualityEngineVersion = &one
	project.MaterialBundle = &officeMaterialBundle{
		SchemaVersion: 1,
		BundleID:      "monthly-materials",
		Items: []officeMaterialBundleItem{{
			MaterialID: "monthly-data", SourceRef: "source-1", Kind: "spreadsheet", Role: "data",
			Period: "2026-08", ExtractedKinds: []string{"table", "formula", "chart", "metadata"}, Confidence: 1,
		}},
	}
	project.CommunicationIntent = &officeCommunicationIntent{
		SchemaVersion: 1,
		IntentID:      "monthly-review",
		Audience: officeCommunicationAudience{
			Primary: "管理层", ProfessionalLevel: "经营管理", ReadingScenario: "月度经营复盘会",
		},
		DecisionGoal:        officeCommunicationDecision{Mode: "approve", Statement: "批准收入纠偏行动"},
		CoreMessage:         "收入事实必须驱动可验收行动",
		InformationPriority: officeInformationPriority{Core: []string{"revenue"}},
		EvidenceRefs:        []string{"revenue"},
		RepresentationChoices: []officeRepresentationChoice{{
			ChoiceID: "report-claim", Representation: "body", Purpose: "报告结论", Rationale: "支持连续阅读",
			InformationTier: "core", FactRefs: []string{"revenue"}, TargetFormats: []string{"docx", "pdf"},
		}},
		DensityBudget: officeCommunicationDensity{
			MaxPages: intPointer(8), MaxNodesPerDiagram: 8, BodyDensity: "balanced", OverflowStrategy: "split_then_appendix",
		},
		ActionContract: []officeCommunicationAction{{
			ActionID: "correct-revenue", Action: "执行收入纠偏", Owner: "经营负责人", Timeframe: "本月",
			AcceptanceCriteria: "收入恢复目标", FactRefs: []string{"revenue"},
		}},
		HumanReviewPoints: []officeCommunicationReview{},
		VisualDirection: &officeVisualDirection{
			Objective:           "让管理层快速理解收入风险并批准行动",
			Tone:                []string{"可信", "克制", "清晰"},
			Hierarchy:           "先结论和关键指标，再证据与行动",
			CompositionGuidance: "根据实际内容密度自适应组织页面，不使用固定页面骨架",
			ImageryPolicy:       "只使用与经营事实直接相关的图表和图形",
			Constraints: []officeVisualConstraint{{
				ConstraintID: "decision-first", Statement: "核心决策结论必须优先出现", Source: "user", Priority: "required", TargetFormats: []string{"docx"},
			}},
			Exclusions: []string{"装饰性插图"}, AssumedDefaults: []string{"正文保持平衡密度"},
		},
	}
	project.Deliverables[0].CommunicationChoiceRefs = []string{"report-claim"}
	project.Deliverables[1].CommunicationChoiceRefs = []string{"report-claim"}
	project.EvidenceChain = []officeEvidenceBinding{{
		EvidenceID: "report-revenue", FactID: "revenue", DeliverableID: "report",
		Representation: "claim", RepresentationChoiceID: "report-claim", Purpose: "报告展示收入事实",
		Kind: "currency", Pattern: `收入[:：]\s*([0-9.]+)`,
	}}
	project.ContentVisualPlan = &officeContentVisualPlan{
		SchemaVersion: 1,
		PlanID:        "monthly-content-plan",
		Narrative: []officeNarrativeSection{{
			SectionID: "executive-summary", Role: "decision", Headline: "收入需要纠偏",
			Purpose: "让管理层基于收入事实批准行动", FactRefs: []string{"revenue"},
			RepresentationChoiceRefs: []string{"report-claim"}, Order: 1,
		}},
		Layouts: []officeDeliverableLayout{{
			DeliverableID: "report", Format: "docx", Density: "balanced", Overflow: "split_then_appendix",
			LayoutIntent: officeAdaptiveLayoutIntent{
				Rationale:       "根据管理层阅读场景突出收入风险和行动",
				ReadingFlow:     "结论到事实再到行动",
				Hierarchy:       "核心结论一级，证据和行动二级",
				Composition:     "按事实数量和文字长度自适应分页与分组",
				ConstraintRefs:  []string{"decision-first"},
				AdaptationRules: []string{"事实增加时将支撑材料移入附录而不改变核心结论顺序"},
			},
			Blocks: []officeLayoutBlock{{
				BlockID: "report-summary", SectionRef: "executive-summary", Kind: "narrative", LayoutRole: "opening-summary",
				Importance: "primary", FactRefs: []string{"revenue"},
			}},
		}},
		RefinementPolicy: officeRefinementPolicy{
			MaxPasses: 2, CandidateStrategy: "score_then_select",
			MandatoryDimensions:  []string{"structure", "visual", "facts", "expression", "editability"},
			DeterministicRepairs: []string{"reflow_text", "split_overflow", "fit_table", "relayout_chart", "contrast_theme", "move_appendix"},
		},
	}
	return project
}

func intPointer(value int) *int { return &value }

func TestOfficeProjectValidationAcceptsMaterialAndContentVisualContracts(t *testing.T) {
	project := contentVisualOfficeProjectForTest()
	if err := validateOfficeProject(project); err != nil {
		t.Fatal(err)
	}
	assessment := buildContentVisualAssessment(project)
	if assessment["configured"] != true || assessment["narrativeSections"] != 1 || assessment["layoutBlocks"] != 1 || assessment["readbackEvidenceClosed"] != true || assessment["evidenceClosedBlocks"] != 1 {
		t.Fatalf("unexpected content visual assessment: %#v", assessment)
	}
}

func TestOfficeProjectValidationRejectsMaterialBundleWithoutCompleteSourceCoverage(t *testing.T) {
	project := contentVisualOfficeProjectForTest()
	project.Sources = append(project.Sources, officeProjectSource{SourceID: "source-2", SHA256: strings.Repeat("3", 64), Format: "docx", Title: "上月报告"})
	err := validateOfficeProject(project)
	if err == nil || !strings.Contains(err.Error(), "cover every OfficeProject source exactly once") {
		t.Fatalf("expected incomplete material coverage rejection, got %v", err)
	}
}

func TestOfficeProjectValidationRejectsContentVisualBlockOutsideNarrativeFacts(t *testing.T) {
	project := contentVisualOfficeProjectForTest()
	project.Facts = append(project.Facts, officeProjectFact{FactID: "profit", Key: "profit", Value: json.RawMessage(`10`), Unit: "CNY", Authority: "source-1:Sheet1!B3", Provenance: "source-1", Confidence: 1})
	project.ContentVisualPlan.Layouts[0].Blocks[0].FactRefs = []string{"profit"}
	err := validateOfficeProject(project)
	if err == nil || !strings.Contains(err.Error(), "outside its narrative section") {
		t.Fatalf("expected cross-section fact rejection, got %v", err)
	}
}

func TestOfficeProjectValidationRejectsContentVisualBlockWithoutDeliverableEvidence(t *testing.T) {
	project := contentVisualOfficeProjectForTest()
	project.EvidenceChain = nil
	err := validateOfficeProject(project)
	if err == nil || !strings.Contains(err.Error(), "no matching readback evidence") {
		t.Fatalf("expected content visual evidence closure rejection, got %v", err)
	}
}

func TestOfficeProjectValidationRejectsMissingRequiredVisualConstraintBinding(t *testing.T) {
	project := contentVisualOfficeProjectForTest()
	project.ContentVisualPlan.Layouts[0].LayoutIntent.ConstraintRefs = nil
	err := validateOfficeProject(project)
	if err == nil || !strings.Contains(err.Error(), "omits required visual constraint") {
		t.Fatalf("expected required visual constraint rejection, got %v", err)
	}
}

func TestPaidGradePresentationRequiresDistinctVisibleBusinessClaims(t *testing.T) {
	facts := map[string]bool{"revenue": true, "risk": true, "action": true}
	evidence := map[string]bool{
		"presentation\x00revenue\x00claim": true,
		"presentation\x00risk\x00claim":    true,
		"presentation\x00action\x00claim":  true,
	}
	forms := map[string]bool{"headline": true, "kpi": true, "risk_matrix": true, "timeline": true, "diagram": true}
	colors := map[string]bool{"primary": true, "positive": true, "warning": true, "risk": true, "neutral": true}
	layout := officeDeliverableLayout{
		DeliverableID: "presentation", Format: "pptx",
		Slides: []officePresentationSlide{
			{SlideNumber: 1, Role: "cover", Conclusion: "2026 年经营复盘", VisualForm: "headline", Hierarchy: []string{"conclusion", "source"}, ColorRole: "primary", AllowSparse: true},
			{SlideNumber: 2, Role: "evidence", Conclusion: "收入超过预算", FactRefs: []string{"revenue"}, VisualForm: "kpi", Hierarchy: []string{"conclusion", "evidence", "source"}, ColorRole: "positive"},
			{SlideNumber: 3, Role: "risk", Conclusion: "交付风险阻断扩张", FactRefs: []string{"risk"}, VisualForm: "risk_matrix", Hierarchy: []string{"conclusion", "evidence", "action"}, ColorRole: "risk"},
			{SlideNumber: 4, Role: "action", Conclusion: "按周关闭交付缺口", FactRefs: []string{"action"}, VisualForm: "timeline", Hierarchy: []string{"conclusion", "evidence", "action"}, ColorRole: "warning"},
		},
	}
	if err := validatePaidGradePresentationSlides(layout, facts, evidence, forms, colors, nil, false); err != nil {
		t.Fatal(err)
	}
	layout.Slides[3].Role = "appendix"
	layout.Slides[3].VisualForm = "diagram"
	layout.Slides[3].AllowSparse = true
	if err := validatePaidGradePresentationSlides(layout, facts, evidence, forms, colors, nil, false); err == nil || !strings.Contains(err.Error(), "source-backed image appendix") {
		t.Fatalf("expected diagram appendix density exemption rejection, got %v", err)
	}
	layout.Slides[3].Role = "action"
	layout.Slides[3].VisualForm = "timeline"
	layout.Slides[3].AllowSparse = false
	layout.Slides[3].Conclusion = layout.Slides[2].Conclusion
	if err := validatePaidGradePresentationSlides(layout, facts, evidence, forms, colors, nil, false); err == nil || !strings.Contains(err.Error(), "invalid slide claim") {
		t.Fatalf("expected duplicate page conclusion rejection, got %v", err)
	}
}

func TestPresentationSparseReceiptSeparatesApprovedAppendixFromBlockingPages(t *testing.T) {
	project := officeProject{ContentVisualPlan: &officeContentVisualPlan{Layouts: []officeDeliverableLayout{{
		DeliverableID: "presentation", Format: "pptx",
		Slides: []officePresentationSlide{
			{SlideNumber: 1, Role: "cover", AllowSparse: true},
			{SlideNumber: 2, Role: "evidence"},
			{SlideNumber: 9, Role: "appendix", VisualForm: "diagram", AllowSparse: true},
			{SlideNumber: 10, Role: "appendix", VisualForm: "image", AssetRefs: []string{"asset-evidence"}, AllowSparse: true},
		},
	}}}}
	blocking, accepted := partitionPresentationSparsePages(project, "presentation", []int{1, 2, 9, 10})
	if !slices.Equal(blocking, []int{2, 9}) {
		t.Fatalf("unexpected blocking sparse pages: %v", blocking)
	}
	if !slices.Equal(accepted, []int{1, 10}) {
		t.Fatalf("unexpected accepted sparse pages: %v", accepted)
	}
}

func TestPptxSlideClaimReadbackKeepsSlideBoundaries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "claims.pptx")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(file)
	for index, text := range []string{"收入超过预算", "交付风险阻断扩张"} {
		entry, createErr := writer.Create("ppt/slides/slide" + strconv.Itoa(index+1) + ".xml")
		if createErr != nil {
			t.Fatal(createErr)
		}
		_, _ = entry.Write([]byte(`<p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><p:cSld><p:spTree><p:sp><p:txBody><a:p><a:r><a:t>` + text + `</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:sld>`))
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	texts, err := extractPptxSlideTexts(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(texts) != 2 || !strings.Contains(texts[0], "收入超过预算") || !strings.Contains(texts[1], "交付风险阻断扩张") {
		t.Fatalf("unexpected slide claim readback: %#v", texts)
	}
}

func TestOfficeProjectQualityExtensionsStayInOneCanonicalModel(t *testing.T) {
	project := minimalOfficeProjectForTest()
	version := 1
	project.Goal.QualityEngineVersion = &version
	project.Goal.LivingDocumentVersion = &version
	project.EvidenceChain = []officeEvidenceBinding{{
		EvidenceID: "report-revenue", FactID: "revenue", DeliverableID: "report",
		Representation: "claim", Purpose: "管理结论引用权威收入", Kind: "currency",
		Pattern: `收入[:：]\s*([0-9.]+)`,
	}}
	project.QualityPolicy = &officeQualityPolicy{
		OfficeIssueReadback: true, BlockSeverities: []string{"error", "warning"},
		BlockSubtypes:        []string{"low_contrast", "duplicate_bullet", "chart_category_series_mismatch", "chart_series_name_missing", "chart_unit_missing"},
		EvidenceTraceability: true,
	}
	project.LivingDocument = &officeLivingDocument{
		SchemaVersion: 1, LineageID: "monthly-review", UpdateMode: "affected_only",
		Dependencies: []officeProjectDependency{
			{DependencyID: "source-report", FromType: "source", FromID: "source-1", ToType: "deliverable", ToID: "report"},
		},
	}
	project.QualityPolicy.LivingDocumentImpact = true
	if err := validateOfficeProject(project); err != nil {
		t.Fatal(err)
	}
}

func TestLivingDocumentDerivedDeliverableInheritsDependencyCoverage(t *testing.T) {
	project := minimalOfficeProjectForTest()
	version := 1
	project.Goal.LivingDocumentVersion = &version
	project.LivingDocument = &officeLivingDocument{
		SchemaVersion: 1, LineageID: "monthly-review", UpdateMode: "affected_only",
		Dependencies: []officeProjectDependency{
			{DependencyID: "source-report", FromType: "source", FromID: "source-1", ToType: "deliverable", ToID: "report"},
		},
	}
	if err := validateOfficeProject(project); err != nil {
		t.Fatal(err)
	}
}

func TestMandatoryOfficeQualityFindingsCannotBeConfiguredAway(t *testing.T) {
	policySeverities := map[string]bool{"error": true}
	policySubtypes := map[string]bool{"some_other_issue": true}
	for _, subtype := range []string{
		"low_contrast", "duplicate_bullet", "text_overflow", "off_slide_content",
		"text_occlusion", "chart_category_series_mismatch", "chart_series_name_missing",
		"chart_unit_missing", "chart_axis_label_density", "chart_axis_series_semantics",
		"font_substitution_risk",
	} {
		issue := officeCLIIssue{Severity: "warning", Subtype: subtype}
		if !officeIssueBlocksDelivery(issue, policySeverities, policySubtypes) {
			t.Fatalf("mandatory Office quality issue was suppressed: %s", subtype)
		}
	}
	if officeIssueBlocksDelivery(officeCLIIssue{Severity: "warning", Subtype: "advisory_only"}, policySeverities, policySubtypes) {
		t.Fatal("an unrelated advisory warning must remain configurable")
	}
}

func TestCompleteCoreChoiceEvidenceRejectsUnprovenExpression(t *testing.T) {
	project := minimalOfficeProjectForTest()
	one := 1
	project.Goal.QualityEngineVersion = &one
	project.CommunicationIntent = &officeCommunicationIntent{
		SchemaVersion: 1,
		IntentID:      "monthly-review",
		Audience: officeCommunicationAudience{
			Primary: "管理层", ProfessionalLevel: "经营管理", ReadingScenario: "月度经营复盘会",
		},
		DecisionGoal:        officeCommunicationDecision{Mode: "approve", Statement: "批准收入纠偏行动"},
		CoreMessage:         "收入事实必须驱动可验收行动",
		InformationPriority: officeInformationPriority{Core: []string{"revenue"}},
		EvidenceRefs:        []string{"revenue"},
		RepresentationChoices: []officeRepresentationChoice{
			{ChoiceID: "report-claim", Representation: "body", Purpose: "报告结论", Rationale: "支持连续阅读", InformationTier: "core", FactRefs: []string{"revenue"}, TargetFormats: []string{"docx"}},
			{ChoiceID: "report-table", Representation: "table", Purpose: "报告摘要表", Rationale: "支持打印核对", InformationTier: "core", FactRefs: []string{"revenue"}, TargetFormats: []string{"docx", "pdf"}},
		},
		DensityBudget:     officeCommunicationDensity{MaxNodesPerDiagram: 8, BodyDensity: "balanced", OverflowStrategy: "split"},
		ActionContract:    []officeCommunicationAction{{ActionID: "correct-revenue", Action: "执行收入纠偏", Owner: "经营负责人", Timeframe: "本月", AcceptanceCriteria: "收入恢复目标", FactRefs: []string{"revenue"}}},
		HumanReviewPoints: []officeCommunicationReview{},
	}
	project.Deliverables[0].CommunicationChoiceRefs = []string{"report-claim", "report-table"}
	project.Deliverables[1].CommunicationChoiceRefs = []string{"report-table"}
	project.EvidenceChain = []officeEvidenceBinding{{
		EvidenceID: "report-revenue", FactID: "revenue", DeliverableID: "report", Representation: "claim",
		RepresentationChoiceID: "report-claim", Purpose: "报告展示权威收入", Kind: "currency", Pattern: `收入[:：]\s*([0-9.]+)`,
	}}
	project.QualityPolicy = &officeQualityPolicy{EvidenceTraceability: true, CompleteCoreChoiceEvidence: true}
	err := validateOfficeProject(project)
	if err == nil || !strings.Contains(err.Error(), "report-table has no evidence binding for fact revenue") {
		t.Fatalf("expected unproven core expression rejection, got %v", err)
	}
	project.EvidenceChain = append(project.EvidenceChain, officeEvidenceBinding{
		EvidenceID: "report-table-revenue", FactID: "revenue", DeliverableID: "report", Representation: "table",
		RepresentationChoiceID: "report-table", Purpose: "报告摘要表展示权威收入", Kind: "currency", Pattern: `收入[:：]\s*([0-9.]+)`,
	})
	if err := validateOfficeProject(project); err != nil {
		t.Fatal(err)
	}
}

func TestOfficeProjectEvidenceRejectsUnboundChartObject(t *testing.T) {
	project := minimalOfficeProjectForTest()
	version := 1
	project.Goal.QualityEngineVersion = &version
	project.EvidenceChain = []officeEvidenceBinding{{
		EvidenceID: "chart-revenue", FactID: "revenue", DeliverableID: "report",
		Representation: "chart", Purpose: "收入趋势", Kind: "currency", Pattern: `收入[:：]\s*([0-9.]+)`,
	}}
	err := validateOfficeProject(project)
	if err == nil || !strings.Contains(err.Error(), "requires objectPath") {
		t.Fatalf("expected chart object path rejection, got %v", err)
	}
}

func TestEnterpriseMemoryIsSourceBoundAndIntegrityChecked(t *testing.T) {
	dir := t.TempDir()
	memoryPath := filepath.Join(dir, "enterprise-memory.json")
	body := []byte(`{"schemaVersion":1,"memoryId":"acme","version":"1","terminology":[{"term":"GMV","preferred":"成交总额","aliases":["交易额"],"sourceRef":"source-1","authority":"source-1:术语表"}],"organizationFacts":[],"requiredStatements":[{"statementId":"review-required","text":"预测数据需人工确认","scope":"forecast","sourceRef":"source-1"}],"formatting":{"dateFormat":"yyyy年m月d日","currencyFormat":"CNY #,##0.00","percentageFormat":"0.0%","numberFormat":"#,##0"}}`)
	if err := os.WriteFile(memoryPath, body, 0o600); err != nil {
		t.Fatal(err)
	}
	hashBytes := sha256.Sum256(body)
	project := minimalOfficeProjectForTest()
	version := 1
	project.Goal.EnterpriseMemoryVersion = &version
	project.EnterpriseMemory = &officeEnterpriseMemory{SchemaVersion: 1, MemoryID: "acme", Version: "1", Definition: "enterprise-memory.json", SHA256: hex.EncodeToString(hashBytes[:]), SourceRefs: []string{"source-1"}}
	if err := validateOfficeProject(project); err != nil {
		t.Fatal(err)
	}
	receipt, err := verifyEnterpriseMemory(project, dir)
	if err != nil {
		t.Fatal(err)
	}
	if receipt["configured"] != true || receipt["terminologyCount"] != 1 {
		t.Fatalf("unexpected enterprise memory receipt: %#v", receipt)
	}
}

func TestEnterpriseMemorySelectsOnlyCurrentTaskSources(t *testing.T) {
	dir := t.TempDir()
	memoryPath := filepath.Join(dir, "enterprise-memory.json")
	body := []byte(`{"schemaVersion":1,"memoryId":"acme","version":"2","terminology":[{"term":"GMV","preferred":"成交总额","aliases":[],"sourceRef":"source-current","authority":"approved"},{"term":"ARR","preferred":"年度经常性收入","aliases":[],"sourceRef":"source-unrelated","authority":"approved"}],"organizationFacts":[],"requiredStatements":[],"approvedVisualAssets":[],"visualPreferences":[],"approvedCompositions":[],"formatting":{"dateFormat":"yyyy年m月d日"}}`)
	if err := os.WriteFile(memoryPath, body, 0o600); err != nil {
		t.Fatal(err)
	}
	hashBytes := sha256.Sum256(body)
	project := minimalOfficeProjectForTest()
	version := 1
	project.Goal.EnterpriseMemoryVersion = &version
	project.EnterpriseMemory = &officeEnterpriseMemory{SchemaVersion: 1, MemoryID: "acme", Version: "2", Definition: "enterprise-memory.json", SHA256: hex.EncodeToString(hashBytes[:]), SourceRefs: []string{"source-current"}}
	receipt, err := verifyEnterpriseMemory(project, dir)
	if err != nil {
		t.Fatal(err)
	}
	if receipt["terminologyCount"] != 1 {
		t.Fatalf("unrelated enterprise memory leaked into the task receipt: %#v", receipt)
	}
}

func TestLivingDocumentImpactTracksChangedFactsWithoutRebuildingEverything(t *testing.T) {
	previous := minimalOfficeProjectForTest()
	current := minimalOfficeProjectForTest()
	previous.LivingDocument = &officeLivingDocument{SchemaVersion: 1, LineageID: "monthly-review", UpdateMode: "affected_only"}
	current.LivingDocument = &officeLivingDocument{
		SchemaVersion: 1, LineageID: "monthly-review", ParentRevision: "1", UpdateMode: "affected_only",
		Dependencies: []officeProjectDependency{
			{DependencyID: "revenue-report", FromType: "fact", FromID: "revenue", ToType: "deliverable", ToID: "report"},
			{DependencyID: "source-report-pdf", FromType: "source", FromID: "source-1", ToType: "deliverable", ToID: "report-pdf"},
		},
	}
	current.Revision = "2"
	current.Facts[0].Value = json.RawMessage(`135`)
	impact, err := calculateProjectImpact(previous, current)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(impact.ChangedInputs, ",") != "fact:revenue" {
		t.Fatalf("unexpected changed input set: %#v", impact.ChangedInputs)
	}
	if strings.Join(impact.AffectedDeliverables, ",") != "report,report-pdf" {
		t.Fatalf("derived PDF did not enter the affected closure: %#v", impact.AffectedDeliverables)
	}
}

func TestOfficeProjectValidationAcceptsOneDiagramSpecAcrossNativeAndPortableOutputs(t *testing.T) {
	project := minimalOfficeProjectForTest()
	version := 1
	project.Goal.DiagramSpecVersion = &version
	project.Goal.DiagramPolicy = "required"
	project.Diagrams = []officeProjectDiagram{{
		Spec:       json.RawMessage(`{"schemaVersion":1,"diagramId":"revenue-flow","type":"flowchart","direction":"left-right","facts":[{"factId":"revenue","sourceId":"source-1","locator":"source-1:Sheet1!B2","summary":"收入","confidence":1}],"nodes":[{"id":"source","label":"数据","factRefs":["revenue"]},{"id":"review","label":"复盘","factRefs":["revenue"]}],"edges":[{"id":"source-review","from":"source","to":"review","factRefs":["revenue"]}]}`),
		Placements: []officeProjectDiagramPlacement{{DeliverableID: "report", TargetPath: "/body"}},
		Export:     &officeProjectDiagramExport{SVGPath: "revenue-flow.svg", PDFPath: "revenue-flow.pdf"},
	}}
	if err := validateOfficeProject(project); err != nil {
		t.Fatal(err)
	}
}

func TestOfficeProjectValidationClosesCommunicationIntentAcrossDiagramSpec(t *testing.T) {
	project := minimalOfficeProjectForTest()
	version := 1
	project.Goal.DiagramSpecVersion = &version
	project.Goal.DiagramPolicy = "required"
	project.CommunicationIntent = &officeCommunicationIntent{
		SchemaVersion: 1,
		IntentID:      "monthly-review",
		Audience: officeCommunicationAudience{
			Primary: "管理层", ProfessionalLevel: "经营管理", ReadingScenario: "月度经营复盘会",
		},
		DecisionGoal:        officeCommunicationDecision{Mode: "approve", Statement: "批准收入纠偏行动"},
		CoreMessage:         "收入事实必须驱动可验收行动",
		InformationPriority: officeInformationPriority{Core: []string{"revenue"}},
		EvidenceRefs:        []string{"revenue"},
		RepresentationChoices: []officeRepresentationChoice{
			{ChoiceID: "management-summary", Representation: "body", Purpose: "形成管理层结论", Rationale: "正文保留完整行动上下文", InformationTier: "core", FactRefs: []string{"revenue"}, TargetFormats: []string{"docx", "pdf"}},
			{ChoiceID: "decision-flow", Representation: "diagram", Purpose: "解释收入判断链路", Rationale: "流程图比连续正文更清楚", InformationTier: "core", FactRefs: []string{"revenue"}, TargetFormats: []string{"docx"}, DiagramID: "revenue-flow"},
		},
		DensityBudget:     officeCommunicationDensity{MaxNodesPerDiagram: 8, BodyDensity: "concise", OverflowStrategy: "split_then_appendix"},
		ActionContract:    []officeCommunicationAction{{ActionID: "correct-revenue", Action: "执行收入纠偏", Owner: "经营负责人", Timeframe: "本月", AcceptanceCriteria: "收入恢复目标", FactRefs: []string{"revenue"}}},
		HumanReviewPoints: []officeCommunicationReview{},
	}
	project.Deliverables[0].CommunicationChoiceRefs = []string{"management-summary"}
	project.Deliverables[1].CommunicationChoiceRefs = []string{"management-summary"}
	project.Diagrams = []officeProjectDiagram{{
		Spec:       json.RawMessage(`{"schemaVersion":1,"diagramId":"revenue-flow","type":"flowchart","direction":"left-right","communication":{"intentId":"monthly-review","representationChoiceId":"decision-flow","purpose":"解释收入判断链路","audience":"管理层","desiredResponse":"批准收入纠偏行动","coreMessage":"收入事实必须驱动可验收行动","maxNodesPerDiagram":8},"facts":[{"factId":"revenue","sourceId":"source-1","locator":"source-1:Sheet1!B2","summary":"收入","confidence":1}],"nodes":[{"id":"source","label":"收入事实","factRefs":["revenue"]},{"id":"action","label":"纠偏行动","factRefs":["revenue"]}],"edges":[{"id":"source-action","from":"source","to":"action","factRefs":["revenue"]}]}`),
		Placements: []officeProjectDiagramPlacement{{DeliverableID: "report", TargetPath: "/body"}},
	}}
	if err := validateOfficeProject(project); err != nil {
		t.Fatal(err)
	}
}

func TestOfficeProjectValidationRejectsUnclassifiedCommunicationEvidence(t *testing.T) {
	project := minimalOfficeProjectForTest()
	project.CommunicationIntent = &officeCommunicationIntent{
		SchemaVersion: 1, IntentID: "monthly-review",
		Audience:     officeCommunicationAudience{Primary: "管理层", ProfessionalLevel: "经营管理", ReadingScenario: "月度经营复盘会"},
		DecisionGoal: officeCommunicationDecision{Mode: "understand", Statement: "理解收入变化"}, CoreMessage: "收入需要关注",
		InformationPriority: officeInformationPriority{}, EvidenceRefs: []string{"revenue"},
		RepresentationChoices: []officeRepresentationChoice{{ChoiceID: "summary", Representation: "body", Purpose: "说明结论", Rationale: "短正文足够", InformationTier: "core", FactRefs: []string{"revenue"}, TargetFormats: []string{"docx"}}},
		DensityBudget:         officeCommunicationDensity{MaxNodesPerDiagram: 18, BodyDensity: "balanced", OverflowStrategy: "split_then_appendix"},
		ActionContract:        []officeCommunicationAction{},
		HumanReviewPoints:     []officeCommunicationReview{},
	}
	err := validateOfficeProject(project)
	if err == nil || !strings.Contains(err.Error(), "classify every evidenceRef") {
		t.Fatalf("expected unclassified evidence rejection, got %v", err)
	}
}

func TestOfficeProjectValidationRejectsIncompleteCommunicationIntent(t *testing.T) {
	project := minimalOfficeProjectForTest()
	project.CommunicationIntent = &officeCommunicationIntent{
		SchemaVersion: 1, IntentID: "monthly-review",
		Audience:     officeCommunicationAudience{Primary: "管理层", ProfessionalLevel: "经营管理", ReadingScenario: "月度经营复盘会"},
		DecisionGoal: officeCommunicationDecision{Mode: "understand", Statement: "理解收入变化"}, CoreMessage: "收入需要关注",
		InformationPriority: officeInformationPriority{Core: []string{"revenue"}}, EvidenceRefs: []string{"revenue"},
		RepresentationChoices: []officeRepresentationChoice{{ChoiceID: "summary", Representation: "body", Purpose: "说明结论", Rationale: "短正文足够", InformationTier: "core", FactRefs: []string{"revenue"}, TargetFormats: []string{"docx"}}},
		DensityBudget:         officeCommunicationDensity{MaxNodesPerDiagram: 18, BodyDensity: "balanced", OverflowStrategy: "split_then_appendix"},
	}
	err := validateOfficeProject(project)
	if err == nil || !strings.Contains(err.Error(), "must be explicitly supplied") {
		t.Fatalf("expected incomplete CommunicationIntent rejection, got %v", err)
	}
}

func TestDiagramSemanticReadbackRequiresEveryVisibleNodeAndEdgeLabel(t *testing.T) {
	identity, err := readDiagramIdentity(json.RawMessage(`{"schemaVersion":1,"diagramId":"semantic-readback","facts":[],"nodes":[{"id":"source","label":"中文材料入口"},{"id":"delivery","label":"可编辑交付包"}],"edges":[{"id":"source-delivery","label":"结构化事实"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	labels := diagramExpectedLabels(identity)
	if missing := missingDiagramLabels("中文材料入口 结构化事实 可编辑交付包", labels); len(missing) != 0 {
		t.Fatalf("expected complete semantic readback, missing %v", missing)
	}
	missing := missingDiagramLabels("中文材料入口 可编辑交付包", labels)
	if len(missing) != 1 || missing[0] != "结构化事实" {
		t.Fatalf("expected the omitted connector label to fail, got %v", missing)
	}
}

func TestDiagramRemovalPathsReplaceGroupsAndWordPictures(t *testing.T) {
	payload := map[string]any{"data": map[string]any{"results": []any{
		map[string]any{"path": "/slide[5]/group[1]", "type": "group", "children": []any{
			map[string]any{"path": "/slide[5]/group[1]/shape[1]", "type": "shape", "format": map[string]any{"alt": "DiagramId:decision-action-flow;DiagramFactRefs:a"}},
		}},
		map[string]any{"path": "/body/p[9]/r[1]", "type": "picture", "text": "DiagramId:decision-action-flow", "format": map[string]any{"alt": "DiagramId:decision-action-flow"}},
	}}}

	paths := diagramRemovalPaths(payload, "DiagramId:decision-action-flow")
	if len(paths) != 2 || paths[0] != "/slide[5]/group[1]" || paths[1] != "/body/p[9]/r[1]" {
		t.Fatalf("unexpected replacement paths: %#v", paths)
	}
}

func TestSVGTextReadbackPreservesChineseLabelsAndEscapes(t *testing.T) {
	visible, err := extractSVGText([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><text><tspan>材料 &amp; 数据</tspan><tspan>智能规划</tspan></text></svg>`))
	if err != nil {
		t.Fatal(err)
	}
	if missing := missingDiagramLabels(visible, []string{"材料&数据", "智能规划"}); len(missing) != 0 {
		t.Fatalf("unexpected SVG semantic readback gaps: %v (%q)", missing, visible)
	}
}

func TestBrandLogoAcceptanceRequiresOneCommonSourceBoundAsset(t *testing.T) {
	root := t.TempDir()
	logo := []byte("brand-logo-fixture")
	digestBytes := sha256.Sum256(logo)
	digest := hex.EncodeToString(digestBytes[:])
	writePackage := func(name string, asset []byte) string {
		path := filepath.Join(root, name)
		file, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		archive := zip.NewWriter(file)
		entry, _ := archive.Create("word/media/logo.png")
		_, _ = entry.Write(asset)
		if err := archive.Close(); err != nil {
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
		return path
	}
	docx := writePackage("report.docx", logo)
	pptx := writePackage("presentation.pptx", logo)
	for _, path := range []string{docx, pptx} {
		found, err := officePackageMatchingAssets(path, []string{digest})
		if err != nil || len(found) != 1 || found[0] != digest {
			t.Fatalf("source-bound logo was not found in %s: %v %v", path, found, err)
		}
	}
	project := officeProject{Deliverables: []officeProjectDeliverable{
		{DeliverableID: "report", Format: "docx"},
		{DeliverableID: "presentation", Format: "pptx"},
	}}
	if !editableDeliverablesShareLogo(project, map[string][]string{"report": {digest}, "presentation": {digest}}) {
		t.Fatal("expected one common logo across editable deliverables")
	}
	if editableDeliverablesShareLogo(project, map[string][]string{"report": {digest}, "presentation": {strings.Repeat("0", 64)}}) {
		t.Fatal("different logo assets must fail cross-file brand consistency")
	}
}

func TestOfficeProjectValidationAcceptsExplicitSmartArtRenderer(t *testing.T) {
	project := minimalOfficeProjectForTest()
	version := 1
	project.Goal.DiagramSpecVersion = &version
	project.Goal.DiagramPolicy = "required"
	project.Diagrams = []officeProjectDiagram{{
		Spec:       json.RawMessage(`{"schemaVersion":1,"diagramId":"smartart-flow","type":"flowchart","direction":"left-right","facts":[],"nodes":[{"id":"source","label":"输入","factRefs":[]},{"id":"review","label":"复核","factRefs":[]}],"edges":[{"id":"source-review","from":"source","to":"review","factRefs":[]}]}`),
		Placements: []officeProjectDiagramPlacement{{DeliverableID: "report", TargetPath: "/body", Renderer: "smartart"}},
	}}
	if err := validateOfficeProject(project); err != nil {
		t.Fatal(err)
	}
}

func TestOfficeProjectValidationRejectsUnknownDiagramRenderer(t *testing.T) {
	project := minimalOfficeProjectForTest()
	version := 1
	project.Goal.DiagramSpecVersion = &version
	project.Goal.DiagramPolicy = "required"
	project.Diagrams = []officeProjectDiagram{{
		Spec:       json.RawMessage(`{"schemaVersion":1,"diagramId":"bad-renderer","type":"flowchart","facts":[],"nodes":[],"edges":[]}`),
		Placements: []officeProjectDiagramPlacement{{DeliverableID: "report", TargetPath: "/body", Renderer: "ooxml"}},
	}}
	err := validateOfficeProject(project)
	if err == nil || !strings.Contains(err.Error(), "renderer must be shapes or smartart") {
		t.Fatalf("expected renderer rejection, got %v", err)
	}
}

func TestOfficeProjectValidationRejectsDiagramPlacementOnWrongFormat(t *testing.T) {
	project := minimalOfficeProjectForTest()
	version := 1
	project.Goal.DiagramSpecVersion = &version
	project.Goal.DiagramPolicy = "required"
	project.Diagrams = []officeProjectDiagram{{
		Spec:       json.RawMessage(`{"schemaVersion":1,"diagramId":"bad-target","facts":[]}`),
		Placements: []officeProjectDiagramPlacement{{DeliverableID: "report", TargetPath: "/slide[1]"}},
	}}
	err := validateOfficeProject(project)
	if err == nil || !strings.Contains(err.Error(), "target format") {
		t.Fatalf("expected target-format rejection, got %v", err)
	}
}

func TestDiagramProjectExecutionIntegration(t *testing.T) {
	officecli := os.Getenv("OFFICECLI_TEST_EXECUTABLE")
	if officecli == "" {
		t.Skip("set OFFICECLI_TEST_EXECUTABLE to run the real editable-diagram integration")
	}
	browser := findBrowser("")
	if browser == "" {
		t.Skip("a Chromium browser is required for the real DiagramSpec PDF integration")
	}
	t.Setenv("OFFICECLI_NO_AUTO_RESIDENT", "1")
	root := t.TempDir()
	docxTemplate := filepath.Join(root, "report-template.docx")
	pptxTemplate := filepath.Join(root, "presentation-template.pptx")
	logoPath := filepath.Join(root, "brand-logo.png")
	logoBody, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(logoPath, logoBody, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{docxTemplate, pptxTemplate} {
		if output, err := commandCombinedOutput(officecli, "create", target, "--json"); err != nil {
			t.Fatalf("create %s: %v %s", target, err, output)
		}
	}
	if output, err := commandCombinedOutput(officecli, "add", pptxTemplate, "/", "--type", "slide", "--json"); err != nil {
		t.Fatalf("add presentation slide: %v %s", err, output)
	}
	if output, err := commandCombinedOutput(officecli, "add", pptxTemplate, "/", "--type", "slide", "--json"); err != nil {
		t.Fatalf("add second presentation slide: %v %s", err, output)
	}
	if output, err := commandCombinedOutput(officecli, "add", docxTemplate, "/body", "--type", "picture", "--prop", "src="+logoPath, "--prop", "width=1cm", "--json"); err != nil {
		t.Fatalf("add report logo: %v %s", err, output)
	}
	for _, slide := range []string{"/slide[1]", "/slide[2]"} {
		if output, err := commandCombinedOutput(officecli, "add", pptxTemplate, slide, "--type", "picture", "--prop", "src="+logoPath, "--prop", "x=0.5cm", "--prop", "y=0.5cm", "--prop", "width=1cm", "--json"); err != nil {
			t.Fatalf("add presentation logo to %s: %v %s", slide, err, output)
		}
	}
	docxHash, _ := fileSHA256(docxTemplate)
	pptxHash, _ := fileSHA256(pptxTemplate)
	themePath := filepath.Join(root, "theme.json")
	theme := officeTheme{
		SchemaVersion: 1, ThemeID: "business-blue", Version: "1.0.1", DisplayName: "商务蓝",
		Colors:  map[string]string{"dk1": "#111827", "lt1": "#FFFFFF", "dk2": "#1F2937", "lt2": "#F3F4F6", "accent1": "#2563EB", "accent2": "#0EA5E9", "accent3": "#14B8A6", "accent4": "#22C55E", "accent5": "#F59E0B", "accent6": "#EF4444", "hlink": "#2563EB", "folHlink": "#7C3AED"},
		Fonts:   map[string]string{"majorLatin": "Arial", "majorEastAsia": "Microsoft YaHei", "minorLatin": "Arial", "minorEastAsia": "Microsoft YaHei"},
		Formats: map[string]any{},
	}
	themeBody, _ := json.Marshal(theme)
	if err := os.WriteFile(themePath, themeBody, 0o600); err != nil {
		t.Fatal(err)
	}
	logoHash, _ := fileSHA256(logoPath)
	profilePath := filepath.Join(root, "brand-profile.json")
	profileBody, _ := json.Marshal(map[string]any{
		"schemaVersion": 1,
		"assets":        []map[string]string{{"sha256": logoHash, "role": "logo"}},
	})
	if err := os.WriteFile(profilePath, profileBody, 0o600); err != nil {
		t.Fatal(err)
	}
	profileHash, _ := fileSHA256(profilePath)
	version := 1
	project := officeProject{
		SchemaVersion: 1, ProjectID: "diagram-integration", Title: "统一智能图形验收", Locale: "zh-CN", Revision: "1",
		Goal:         officeProjectGoal{Instruction: "用同一语义图生成可编辑 Word、PPT、SVG 和 PDF。", TargetFormats: []string{"docx", "pptx"}, PreserveBrand: true, DiagramSpecVersion: &version, DiagramPolicy: "required"},
		Brand:        officeProjectBrand{ThemeID: "business-blue", Version: "1.0.1", Definition: "theme.json", Profile: "brand-profile.json", ProfileSHA256: profileHash},
		Templates:    []officeProjectTemplate{{TemplateID: "report-template", Format: "docx", Path: "report-template.docx", SHA256: docxHash}, {TemplateID: "presentation-template", Format: "pptx", Path: "presentation-template.pptx", SHA256: pptxHash}},
		Deliverables: []officeProjectDeliverable{{DeliverableID: "report", Format: "docx", Path: "report.docx", Purpose: "可编辑报告", TemplateID: "report-template", RequiredChecks: []string{"editable_source_open"}}, {DeliverableID: "presentation", Format: "pptx", Path: "presentation.pptx", Purpose: "可编辑演示", TemplateID: "presentation-template", RequiredChecks: []string{"editable_source_open"}}},
		Diagrams: []officeProjectDiagram{
			{
				Spec:       json.RawMessage(`{"schemaVersion":1,"diagramId":"delivery-architecture","type":"architecture","title":"统一智能图形","direction":"top-down","facts":[],"nodes":[{"id":"materials","label":"Office 与 MarkItDown 材料","factRefs":[]},{"id":"planner","label":"LLMRouter 语义规划","factRefs":[]},{"id":"spec","label":"DiagramSpec","shape":"database","factRefs":[]},{"id":"outputs","label":"Word / PPT / SVG / PDF","factRefs":[]}],"edges":[{"id":"materials-planner","from":"materials","to":"planner","factRefs":[]},{"id":"planner-spec","from":"planner","to":"spec","factRefs":[]},{"id":"spec-outputs","from":"spec","to":"outputs","factRefs":[]}]}`),
				Placements: []officeProjectDiagramPlacement{{DeliverableID: "report", TargetPath: "/body"}, {DeliverableID: "presentation", TargetPath: "/slide[1]"}},
				Export:     &officeProjectDiagramExport{SVGPath: "delivery-architecture.svg", PDFPath: "delivery-architecture.pdf"},
			},
			{
				Spec:       json.RawMessage(`{"schemaVersion":1,"diagramId":"delivery-checks","type":"flowchart","title":"交付验收子图","direction":"left-right","facts":[],"nodes":[{"id":"editable","label":"可编辑源文件","factRefs":[]},{"id":"facts","label":"事实一致性","factRefs":[]},{"id":"visual","label":"中文排版检查","factRefs":[]},{"id":"approved","label":"验收通过","factRefs":[]}],"edges":[{"id":"editable-facts","from":"editable","to":"facts","factRefs":[]},{"id":"facts-visual","from":"facts","to":"visual","factRefs":[]},{"id":"visual-approved","from":"visual","to":"approved","factRefs":[]}]}`),
				Placements: []officeProjectDiagramPlacement{{DeliverableID: "report", TargetPath: "/body"}, {DeliverableID: "presentation", TargetPath: "/slide[2]"}},
				Export:     &officeProjectDiagramExport{SVGPath: "delivery-checks.svg", PDFPath: "delivery-checks.pdf"},
			},
		},
		ExecutionOrder:   []string{"report", "presentation"},
		AcceptancePolicy: officeAcceptancePolicy{EditableSourceOpen: true, NoTextClipping: true, NoMissingFonts: true},
	}
	projectBody, _ := json.Marshal(project)
	projectPath := filepath.Join(root, "office-project.json")
	if err := os.WriteFile(projectPath, projectBody, 0o600); err != nil {
		t.Fatal(err)
	}
	outDir := filepath.Join(root, "outputs")
	if err := projectExecuteCommand([]string{projectPath, "--out-dir", outDir, "--officecli", officecli, "--browser", browser}); err != nil {
		if acceptance, ok := err.(*officeProjectAcceptanceError); ok {
			body, _ := json.MarshalIndent(acceptance.Inspection, "", "  ")
			t.Log(string(body))
		}
		t.Fatal(err)
	}
	// Independent verification must not depend on a private, mutable
	// .acceptance directory surviving packaging or transfer.
	if err := os.RemoveAll(filepath.Join(outDir, ".acceptance")); err != nil {
		t.Fatal(err)
	}
	if err := projectCheckCommand([]string{projectPath, "--out-dir", outDir, "--officecli", officecli, "--browser", browser}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"report.docx", "presentation.pptx", "delivery-architecture.svg", "delivery-architecture.pdf", "delivery-checks.svg", "delivery-checks.pdf"} {
		if _, err := os.Stat(filepath.Join(outDir, name)); err != nil {
			t.Fatalf("missing integration artifact %s: %v", name, err)
		}
	}
}

func TestSVGDimensionsRequireBoundedCentimeters(t *testing.T) {
	width, height, err := svgDimensionsCM(`<svg width="29.7cm" height="21cm" viewBox="0 0 29.7 21"></svg>`)
	if err != nil || width != 29.7 || height != 21 {
		t.Fatalf("unexpected dimensions: width=%v height=%v err=%v", width, height, err)
	}
	if _, _, err := svgDimensionsCM(`<svg width="1000px" height="500px"></svg>`); err == nil {
		t.Fatal("expected unitless/non-cm SVG dimensions to be rejected")
	}
	if _, _, err := svgDimensionsCM(`<svg width="201cm" height="1cm"></svg>`); err == nil {
		t.Fatal("expected oversized SVG dimensions to be rejected")
	}
}

func TestStandaloneSVGRejectsExecutableAndExternalResources(t *testing.T) {
	if err := validateStandaloneSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><rect width="1" height="1"/></svg>`)); err != nil {
		t.Fatal(err)
	}
	for _, unsafe := range []string{`<svg><script>alert(1)</script></svg>`, `<svg><image href="https://example.com/a.png"/></svg>`, `<svg><foreignObject/></svg>`} {
		if err := validateStandaloneSVG([]byte(unsafe)); err == nil {
			t.Fatalf("expected unsafe SVG to be rejected: %s", unsafe)
		}
	}
}

func TestSVGToPDFUsageIsPublicAndHostNeutral(t *testing.T) {
	usage := commandUsage("svg-to-pdf")
	if !strings.Contains(usage, "diagram.svg") || strings.Contains(strings.ToLower(usage), "astraclaw") {
		t.Fatalf("unexpected svg-to-pdf usage: %s", usage)
	}
}

func TestOfficeProjectValidationRejectsPDFWithoutEditableDerivation(t *testing.T) {
	project := minimalOfficeProjectForTest()
	project.Deliverables[1].DerivedFrom = ""
	err := validateOfficeProject(project)
	if err == nil || !strings.Contains(err.Error(), "must derive") {
		t.Fatalf("expected editable derivation rejection, got %v", err)
	}
}

func TestTypedProjectFactsPreserveRawAndDisplaySemantics(t *testing.T) {
	project := minimalOfficeProjectForTest()
	project.Facts[0].ValueType = "number"
	project.Facts[0].Display = "12,480"
	project.Facts[0].Value = json.RawMessage(`12480`)
	if err := validateOfficeProject(project); err != nil {
		t.Fatal(err)
	}
	project.Facts[0].Value = json.RawMessage(`"12,480"`)
	if err := validateOfficeProject(project); err == nil || !strings.Contains(err.Error(), "numeric raw value") {
		t.Fatalf("expected typed numeric fact rejection, got %v", err)
	}
}

func TestTypedProjectFactsUseDisplayForVisibleEvidenceAndRawForArithmetic(t *testing.T) {
	fact := officeProjectFact{Value: json.RawMessage(`12480`), ValueType: "number", Display: "12,480"}
	if got := string(officeProjectFactComparisonValue(fact, "exact_text")); got != `"12,480"` {
		t.Fatalf("visible evidence should use display text, got %s", got)
	}
	if got := string(officeProjectFactComparisonValue(fact, "numeric")); got != `12480` {
		t.Fatalf("numeric evidence should use raw value, got %s", got)
	}
	percentage := officeProjectFact{Value: json.RawMessage(`1.067`), ValueType: "percentage", Display: "106.7%"}
	actual := json.RawMessage(`"106.7%"`)
	equal, err := consistencyValuesEqual("percentage", officeProjectFactComparisonValue(percentage, "percentage"), actual)
	if err != nil || !equal {
		t.Fatalf("percentage raw/display semantics diverged: equal=%v err=%v", equal, err)
	}
}

func TestProjectMergeDataUsesTypedFactDisplay(t *testing.T) {
	project := minimalOfficeProjectForTest()
	project.Facts[0].Value = json.RawMessage(`12480`)
	project.Facts[0].ValueType = "number"
	project.Facts[0].Display = "12,480"
	merged := projectMergeData(project, nil)
	if merged[project.Facts[0].Key] != "12,480" || merged["fact."+project.Facts[0].FactID] != "12,480" {
		t.Fatalf("merge data lost typed display: %#v", merged)
	}
}

func TestQualityGateCannotSuppressPercentageThresholdOrPrintLayoutFailures(t *testing.T) {
	for _, subtype := range []string{"chart_percentage_axis_format", "chart_threshold_missing", "excel_print_layout"} {
		if !mandatoryOfficeQualitySubtypes[subtype] {
			t.Fatalf("expected %s to be mandatory", subtype)
		}
	}
}

func TestOfficeProjectCheckpointRestoresVerifiedCompletedOutputs(t *testing.T) {
	root := t.TempDir()
	projectPath := filepath.Join(root, "office-project.json")
	if err := os.WriteFile(projectPath, []byte(`{"project":"checkpoint"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	project := minimalOfficeProjectForTest()
	outDir := filepath.Join(root, "delivery")
	stage, checkpointPath, checkpoint, err := openOfficeProjectExecutionCheckpoint(project, projectPath, outDir, false)
	if err != nil {
		t.Fatal(err)
	}
	artifact := filepath.Join(stage, "report.docx")
	if err := os.WriteFile(artifact, []byte("completed-artifact"), 0o600); err != nil {
		t.Fatal(err)
	}
	hash, _ := fileSHA256(artifact)
	checkpoint.Completed["report"] = officeProjectCheckpointOutput{Path: "report.docx", SHA256: hash}
	if err := saveOfficeProjectExecutionCheckpoint(checkpointPath, checkpoint); err != nil {
		t.Fatal(err)
	}
	_, _, resumed, err := openOfficeProjectExecutionCheckpoint(project, projectPath, outDir, false)
	if err != nil {
		t.Fatal(err)
	}
	outputs, err := restoreOfficeProjectCheckpointOutputs(resumed, stage, map[string]officeProjectDeliverable{
		"report": {DeliverableID: "report", Path: "report.docx"},
	})
	if err != nil || outputs["report"] != artifact {
		t.Fatalf("checkpoint output was not resumed: outputs=%v err=%v", outputs, err)
	}
	if ids := restoredOfficeProjectDeliverableIDs(outputs); !slices.Equal(ids, []string{"report"}) {
		t.Fatalf("resume receipt lost restored deliverable identity: %v", ids)
	}
}

func TestOfficeProjectValidationAcceptsExistingFileEditBinding(t *testing.T) {
	project := minimalOfficeProjectForTest()
	project.Sources = append(project.Sources, officeProjectSource{SourceID: "prior-report", SHA256: strings.Repeat("3", 64), Format: "docx", Title: "上月报告", Path: "prior-report.docx", Role: "baseline", UseAsBaseline: true})
	project.Deliverables[0].TemplateID = ""
	project.Deliverables[0].BaselineSourceID = "prior-report"
	project.Deliverables[0].EditScript = "report-edits.json"
	project.Deliverables[0].SourceRefs = append(project.Deliverables[0].SourceRefs, "prior-report")
	if err := validateOfficeProject(project); err != nil {
		t.Fatal(err)
	}
}

func TestQualityLivingEditBindingRequiresScriptIntegrity(t *testing.T) {
	project := minimalOfficeProjectForTest()
	one := 1
	project.Goal.QualityEngineVersion = &one
	project.QualityPolicy = &officeQualityPolicy{}
	project.Sources = append(project.Sources, officeProjectSource{SourceID: "prior-report", SHA256: strings.Repeat("3", 64), Format: "docx", Title: "上月报告", Path: "prior-report.docx", Role: "baseline", UseAsBaseline: true})
	project.Deliverables[0].TemplateID = ""
	project.Deliverables[0].BaselineSourceID = "prior-report"
	project.Deliverables[0].EditScript = "report-edits.json"
	project.Deliverables[0].SourceRefs = append(project.Deliverables[0].SourceRefs, "prior-report")
	if err := validateOfficeProject(project); err == nil || !strings.Contains(err.Error(), "editScriptSha256") {
		t.Fatalf("expected deterministic edit-script integrity rejection, got %v", err)
	}
	project.Deliverables[0].EditScriptSHA256 = strings.Repeat("a", 64)
	if err := validateOfficeProject(project); err != nil {
		t.Fatal(err)
	}
}

func TestDeliveryQualityAssessmentReturnsFiveDimensionsAndDecision(t *testing.T) {
	project := minimalOfficeProjectForTest()
	assessment := buildDeliveryQualityAssessment(project, []officeProjectIssue{{Code: "consistency.warning", Message: "review"}})
	if assessment["status"] != "needs_confirmation" {
		t.Fatalf("unexpected delivery status: %#v", assessment)
	}
	if assessment["deliveryClass"] != "requires_confirmation" {
		t.Fatalf("confirmation must not be described as a paid-grade visual pass: %#v", assessment)
	}
	dimensions := assessment["dimensions"].(map[string]result)
	for _, name := range []string{"structure", "visual", "facts", "expression", "editability"} {
		if dimensions[name] == nil {
			t.Fatalf("missing quality dimension %s", name)
		}
	}
	assessment = buildDeliveryQualityAssessment(project, []officeProjectIssue{{Code: "trace.fact_mismatch", Message: "bad"}})
	if assessment["status"] != "undeliverable" {
		t.Fatalf("fact mismatch must block delivery: %#v", assessment)
	}
	assessment = buildDeliveryQualityAssessment(project, []officeProjectIssue{{Code: "quality.visual_render_unreadable", Message: "too small"}})
	dimensions = assessment["dimensions"].(map[string]result)
	if dimensions["visual"]["status"] != "failed" || dimensions["structure"]["status"] != "passed" {
		t.Fatalf("rendered visual defects must be classified as visual: %#v", dimensions)
	}
	project.QualityPolicy = &officeQualityPolicy{RequirePaidGradeVisuals: true}
	assessment = buildDeliveryQualityAssessment(project, nil)
	visualEvidence := assessment["visualEvidence"].(result)
	if assessment["deliveryClass"] != "technical_delivery" || visualEvidence["paidGradeVisualVerified"] != false || visualEvidence["claimLevel"] != "automated_technical_checks_only" || visualEvidence["humanVisualReviewRequired"] != true {
		t.Fatalf("automated checks must not claim paid-grade visual verification: %#v", assessment)
	}
}

func TestPaidGradeSlideMetricsRejectCardOnlySparseComposition(t *testing.T) {
	children := []officeCLINode{}
	for index := 0; index < 4; index++ {
		children = append(children, officeCLINode{
			Type: "shape", Text: "重复卡片", Format: map[string]any{
				"x": fmt.Sprintf("%dpt", 40+index*150), "y": "80pt", "width": "120pt", "height": "90pt",
				"fill": "#0B5CAD", "geometry": "roundRect",
			},
		})
	}
	metrics := measurePaidGradeSlide(officeCLINode{Type: "slide", Children: children}, 960, 540)
	if metrics.CardCount != 4 || metrics.SemanticVisuals != 0 || metrics.OccupiedHeightRatio >= 0.55 {
		t.Fatalf("unexpected card-only composition metrics: %#v", metrics)
	}

	children = append(children, officeCLINode{Type: "chart", Format: map[string]any{"x": "80pt", "y": "210pt", "width": "760pt", "height": "250pt"}})
	metrics = measurePaidGradeSlide(officeCLINode{Type: "slide", Children: children}, 960, 540)
	if metrics.SemanticVisuals == 0 || metrics.MainVisualAreaRatio < 0.1 || metrics.OccupiedHeightRatio < 0.55 {
		t.Fatalf("content-specific chart should create a substantive focal composition: %#v", metrics)
	}
}

func TestPaidGradeSlideMetricsDetectDominantEmptyContainerWithTinyVisual(t *testing.T) {
	slide := officeCLINode{Type: "slide", Children: []officeCLINode{
		{Type: "shape", Text: "附录｜经营事实到管理动作", Format: map[string]any{"x": "48pt", "y": "28pt", "width": "840pt", "height": "58pt", "size": "34pt"}},
		{Type: "shape", Format: map[string]any{"x": "60pt", "y": "118pt", "width": "840pt", "height": "326pt", "fill": "#F7F9FC", "geometry": "roundRect"}},
		{Type: "group", Format: map[string]any{"x": "486pt", "y": "432pt", "width": "247pt", "height": "66pt"}},
	}}
	metrics := measurePaidGradeSlide(slide, 960, 540)
	if metrics.EmptyContainerAreaRatio < 0.30 || metrics.MainVisualAreaRatio >= 0.10 {
		t.Fatalf("dominant empty container and tiny focal diagram must be measurable: %#v", metrics)
	}

	slide.Children[2].Format = map[string]any{"x": "80pt", "y": "130pt", "width": "800pt", "height": "280pt"}
	metrics = measurePaidGradeSlide(slide, 960, 540)
	if metrics.MainVisualAreaRatio < 0.10 {
		t.Fatalf("a properly sized diagram must satisfy the main-focus threshold: %#v", metrics)
	}
}

func TestPaidGradeSlideMetricsDetectNarrowCanvasAndWeakTitle(t *testing.T) {
	children := []officeCLINode{
		{Type: "shape", Text: "结论标题", Format: map[string]any{"x": "48pt", "y": "32pt", "width": "624pt", "height": "58pt", "size": "25pt"}},
		{Type: "chart", Format: map[string]any{"x": "48pt", "y": "120pt", "width": "624pt", "height": "330pt"}},
	}
	metrics := measurePaidGradeSlide(officeCLINode{Type: "slide", Children: children}, 960, 540)
	if metrics.OccupiedWidthRatio >= 0.78 || metrics.TitleTextSize != 25 {
		t.Fatalf("narrow legacy composition should be measurable: %#v", metrics)
	}
	children[0].Format["width"] = "840pt"
	children[0].Format["size"] = "35pt"
	children[1].Format["width"] = "840pt"
	metrics = measurePaidGradeSlide(officeCLINode{Type: "slide", Children: children}, 960, 540)
	if metrics.OccupiedWidthRatio < 0.78 || metrics.TitleTextSize != 35 {
		t.Fatalf("widescreen editorial composition should satisfy span and hierarchy: %#v", metrics)
	}
}

func TestPaidGradeSlideMetricsRejectDefaultChartsAndDecorativeEnglishTags(t *testing.T) {
	slide := officeCLINode{Type: "slide", Children: []officeCLINode{
		{Type: "textbox", Text: "COST OF WAITING", Format: map[string]any{"x": "48pt", "y": "32pt", "width": "300pt", "height": "40pt", "size": "32pt"}},
		{Type: "chart", Format: map[string]any{"x": "48pt", "y": "100pt", "width": "840pt", "height": "350pt", "gridlines": "true"}, Children: []officeCLINode{
			{Type: "series", Format: map[string]any{"color": "#4472C4"}},
			{Type: "series", Format: map[string]any{"color": "#ED7D31"}},
		}},
	}}
	metrics := measurePaidGradeSlide(slide, 960, 540)
	if metrics.DefaultChartCount != 1 || metrics.EnglishTagCount != 1 {
		t.Fatalf("default chart and decorative English labels must be measurable: %#v", metrics)
	}
	violations := storyboardExcludedContentViolations(metrics, []string{"排除默认网格线与默认图例", "禁止无意义英文标签"})
	if len(violations) != 2 {
		t.Fatalf("storyboard exclusions must be checked against editable readback, got %v", violations)
	}
	slide.Children[1].Format["gridlines"] = "false"
	slide.Children[1].Children[0].Format["color"] = "#1F4E78"
	slide.Children[1].Children[1].Format["color"] = "#94A3B8"
	slide.Children[0].Text = "不行动成本"
	metrics = measurePaidGradeSlide(slide, 960, 540)
	if metrics.DefaultChartCount != 0 || metrics.EnglishTagCount != 0 {
		t.Fatalf("authored chart palette and Chinese label should pass: %#v", metrics)
	}
}

func TestPresentationVisualFormsRecognizeEditorialComparisonAndTimeline(t *testing.T) {
	comparison := officeCLINode{Type: "slide", Children: []officeCLINode{
		{Type: "shape", Text: "维持现状", Format: map[string]any{"x": "60pt", "y": "150pt", "width": "250pt", "height": "240pt", "fill": "#FFF7F7"}},
		{Type: "shape", Text: "基准优化", Format: map[string]any{"x": "355pt", "y": "150pt", "width": "250pt", "height": "240pt", "fill": "#FFFBEB"}},
		{Type: "shape", Text: "推荐方案", Format: map[string]any{"x": "650pt", "y": "130pt", "width": "250pt", "height": "260pt", "fill": "accent1"}},
	}}
	if ok, reason := presentationVisualFormMatches(comparison, "comparison"); !ok {
		t.Fatalf("three differentiated option columns should match comparison: %s", reason)
	}
	asymmetricComparison := officeCLINode{Type: "slide", Children: []officeCLINode{
		{Type: "shape", Text: "建议方案", Format: map[string]any{"x": "60pt", "y": "142pt", "width": "515pt", "height": "258pt", "fill": "#eef3ff"}},
		{Type: "shape", Text: "维持现状", Format: map[string]any{"x": "635pt", "y": "154pt", "width": "265pt", "height": "102pt", "fill": "#fff1f2"}},
		{Type: "shape", Text: "基准优化", Format: map[string]any{"x": "635pt", "y": "294pt", "width": "265pt", "height": "106pt", "fill": "#fffbeb"}},
	}}
	if ok, reason := presentationVisualFormMatches(asymmetricComparison, "comparison"); !ok {
		t.Fatalf("dominant recommendation with stacked alternatives should match comparison: %s", reason)
	}

	timeline := officeCLINode{Type: "slide", Children: []officeCLINode{
		{Type: "shape", Text: "1", Format: map[string]any{"geometry": "ellipse"}},
		{Type: "shape", Text: "2", Format: map[string]any{"geometry": "ellipse"}},
		{Type: "shape", Text: "3", Format: map[string]any{"geometry": "ellipse"}},
		{Type: "connector"}, {Type: "connector"},
	}}
	if ok, reason := presentationVisualFormMatches(timeline, "timeline"); !ok {
		t.Fatalf("connected milestone nodes should match timeline: %s", reason)
	}

	editorial := officeCLINode{Type: "slide", Children: []officeCLINode{
		{Type: "shape", Text: "风险信号", Format: map[string]any{"x": "60pt", "y": "146pt", "width": "420pt", "height": "248pt", "fill": "#991B1B"}},
		{Type: "shape", Text: "增长构成", Format: map[string]any{"x": "536pt", "y": "150pt", "width": "364pt", "height": "100pt", "fill": "none"}},
	}}
	if ok, reason := presentationVisualFormMatches(editorial, "composition"); !ok {
		t.Fatalf("dominant panel with opposite evidence should match editorial split: %s", reason)
	}
}

func TestCommunicationDecisionDepthRequiresEvidenceAndExecutableAction(t *testing.T) {
	project := contentVisualOfficeProjectForTest()
	project.Goal.DeliveryScenario = "business_review"
	project.QualityPolicy = &officeQualityPolicy{RequirePaidGradeVisuals: true}
	project.Facts[0].ValueType = "currency"
	project.ContentVisualPlan.Narrative[0].Role = "risk"
	for _, item := range []struct {
		id  string
		key string
	}{
		{id: "customer-segment", key: "customer_segment"},
		{id: "product-analysis", key: "product_portfolio"},
		{id: "scenario-analysis", key: "scenario_forecast"},
		{id: "inaction-cost", key: "cost_of_inaction"},
	} {
		project.Facts = append(project.Facts, officeProjectFact{FactID: item.id, Key: item.key, Value: json.RawMessage(`"source-backed"`), ValueType: "text", Display: "已有材料", Authority: "source-1:经营汇总", Provenance: "source-1", Confidence: 1})
		project.ContentVisualPlan.Narrative[0].FactRefs = append(project.ContentVisualPlan.Narrative[0].FactRefs, item.id)
	}
	project.CommunicationIntent.ActionContract[0].Milestones = []string{"完成根因复盘", "复验交付能力"}
	project.CommunicationIntent.ActionContract[0].Resources = []string{"交付工程师 2 人周"}
	project.CommunicationIntent.ActionContract[0].Dependencies = []string{"客户确认变更窗口"}
	project.CommunicationIntent.ActionContract[0].Threshold = "收入恢复到计划值"
	project.CommunicationIntent.ActionContract[0].Escalation = "连续两周未达标则提交经营会决策"
	if issues := inspectCommunicationDecisionDepth(project); len(issues) != 0 {
		t.Fatalf("complete source-backed decision contract should pass: %#v", issues)
	}

	project.CommunicationIntent.ActionContract[0].Threshold = ""
	project.Facts[0].ValueType = "text"
	issues := inspectCommunicationDecisionDepth(project)
	codes := map[string]bool{}
	for _, issue := range issues {
		codes[issue.Code] = true
	}
	if !codes["confirmation.action_contract_incomplete"] || !codes["confirmation.quantitative_risk_evidence_missing"] {
		t.Fatalf("missing decision evidence must become explicit confirmation points: %#v", issues)
	}
	assessment := buildDeliveryQualityAssessment(project, issues)
	if assessment["status"] != "needs_confirmation" {
		t.Fatalf("confirmation findings must not masquerade as deliverable or become an unexplained hard failure: %#v", assessment)
	}
}

func TestCommunicationDecisionDepthDoesNotInventMissingBusinessAnalysis(t *testing.T) {
	project := contentVisualOfficeProjectForTest()
	project.Goal.DeliveryScenario = "business_review"
	project.QualityPolicy = &officeQualityPolicy{RequirePaidGradeVisuals: true}
	project.CommunicationIntent.ActionContract = nil
	issues := inspectCommunicationDecisionDepth(project)
	codes := map[string]bool{}
	for _, issue := range issues {
		codes[issue.Code] = true
	}
	for _, expected := range []string{"confirmation.action_contract_missing", "confirmation.quantitative_risk_evidence_missing", "confirmation.decision_analysis_evidence_missing"} {
		if !codes[expected] {
			t.Fatalf("missing source evidence must require confirmation instead of being invented; missing %s in %#v", expected, issues)
		}
	}
	assessment := buildDeliveryQualityAssessment(project, issues)
	if assessment["status"] != "needs_confirmation" || assessment["deliveryClass"] != "requires_confirmation" {
		t.Fatalf("missing analysis evidence must remain a visible confirmation boundary: %#v", assessment)
	}
}

func TestVisualRelayoutCandidatesAreDistinctAndFinite(t *testing.T) {
	base := officeNormalizedRect{X: 0.2, Y: 0.2, Width: 0.5, Height: 0.4, Confidence: 1}
	candidates := visualRelayoutCandidates(base, 16.0/9.0, 960, 540)
	if len(candidates) != 3 {
		t.Fatalf("expected three deterministic visual candidates, got %#v", candidates)
	}
	seen := map[string]bool{}
	for _, candidate := range candidates {
		key := fmt.Sprintf("%.3f/%.3f/%.3f/%.3f", candidate.Bounds.X, candidate.Bounds.Y, candidate.Bounds.Width, candidate.Bounds.Height)
		if seen[key] || candidate.Bounds.Width <= 0 || candidate.Bounds.Height <= 0 || candidate.Bounds.X+candidate.Bounds.Width > 1 || candidate.Bounds.Y+candidate.Bounds.Height > 1 {
			t.Fatalf("invalid or duplicate visual repair candidate: %#v", candidates)
		}
		seen[key] = true
	}
}

func TestVisualRelayoutCandidatesUseRealCropAndBaseMediaVariants(t *testing.T) {
	root := t.TempDir()
	width, height := 640, 480
	asset := officeVisualAsset{
		Path: "source.png", NormalizedPath: "normalized.png", NormalizedPixelWidth: &width, NormalizedPixelHeight: &height,
		Variants: []officeVisualAssetVariant{
			{VariantID: "crop-square", Path: "variants/crop-square.png", Purpose: "layout_crop", PixelWidth: 480, PixelHeight: 480},
			{VariantID: "crop-standard", Path: "variants/crop-standard.png", Purpose: "layout_crop", PixelWidth: 640, PixelHeight: 480},
			{VariantID: "crop-widescreen", Path: "variants/crop-widescreen.png", Purpose: "layout_crop", PixelWidth: 640, PixelHeight: 360},
		},
	}
	base := officeNormalizedRect{X: 0.2, Y: 0.2, Width: 0.5, Height: 0.4, Confidence: 1}
	candidates := visualRelayoutCandidatesForAsset(root, asset, "light", base, 4.0/3, 960, 540)
	if len(candidates) != 3 || candidates[0].VariantID != "crop-standard" || candidates[0].AssetPath != filepath.Join(root, "variants/crop-standard.png") {
		t.Fatalf("focused crop candidate must use the closest real crop variant: %#v", candidates)
	}
	for _, candidate := range candidates[1:] {
		if candidate.AssetPath != filepath.Join(root, "normalized.png") {
			t.Fatalf("non-crop candidates must restore the normalized source media: %#v", candidates)
		}
	}
}

func TestCommunicationIntentDecisionRequiresOwnedAction(t *testing.T) {
	project := minimalOfficeProjectForTest()
	project.CommunicationIntent = &officeCommunicationIntent{
		SchemaVersion: 1, IntentID: "decision-intent",
		Audience:            officeCommunicationAudience{Primary: "management", ProfessionalLevel: "professional", ReadingScenario: "meeting"},
		DecisionGoal:        officeCommunicationDecision{Mode: "approve", Statement: "approve the plan"},
		CoreMessage:         "approve the plan",
		InformationPriority: officeInformationPriority{Core: []string{}}, EvidenceRefs: []string{},
		RepresentationChoices: []officeRepresentationChoice{{ChoiceID: "report-body", Representation: "body", Purpose: "decision", Rationale: "readable", InformationTier: "core", FactRefs: []string{}, TargetFormats: []string{"docx"}}},
		DensityBudget:         officeCommunicationDensity{MaxNodesPerDiagram: 8, BodyDensity: "balanced", OverflowStrategy: "split"},
		ActionContract:        []officeCommunicationAction{}, HumanReviewPoints: []officeCommunicationReview{},
	}
	project.Deliverables[0].CommunicationChoiceRefs = []string{"report-body"}
	project.Deliverables[1].CommunicationChoiceRefs = []string{}
	if err := validateOfficeProject(project); err == nil || !strings.Contains(err.Error(), "requires at least one action") {
		t.Fatalf("expected missing action contract rejection, got %v", err)
	}
}

func TestForcedProjectCommitPreservesOneClickRollback(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "delivery")
	staged := filepath.Join(root, "staged")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(staged, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "value.txt"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staged, "value.txt"), []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	rollback, err := commitProjectDirectory(staged, target, true)
	if err != nil || rollback != target+".rollback" {
		t.Fatalf("forced commit did not preserve rollback: path=%s err=%v", rollback, err)
	}
	if err := projectRollbackCommand([]string{"--out-dir", target}); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(target, "value.txt"))
	if err != nil || string(body) != "old" {
		t.Fatalf("rollback did not restore previous delivery: value=%q err=%v", body, err)
	}
}

func TestOfficeProjectValidationRejectsUnboundBaseline(t *testing.T) {
	project := minimalOfficeProjectForTest()
	project.Sources = append(project.Sources, officeProjectSource{SourceID: "prior-report", SHA256: strings.Repeat("3", 64), Format: "docx", Title: "上月报告", Path: "prior-report.docx", Role: "baseline", UseAsBaseline: true})
	project.Deliverables[0].TemplateID = ""
	project.Deliverables[0].BaselineSourceID = "prior-report"
	project.Deliverables[0].EditScript = "report-edits.json"
	err := validateOfficeProject(project)
	if err == nil || !strings.Contains(err.Error(), "sourceRefs") {
		t.Fatalf("expected baseline source binding rejection, got %v", err)
	}
}

func TestOfficeProjectValidationRejectsBrandSourceWithoutProfileEvidence(t *testing.T) {
	project := minimalOfficeProjectForTest()
	project.Brand.SourceRef = "source-1"
	err := validateOfficeProject(project)
	if err == nil || !strings.Contains(err.Error(), "profile binding") {
		t.Fatalf("expected local brand profile rejection, got %v", err)
	}
}

func TestOfficeProjectExtractionUsesRuntimeReadbackInsteadOfCallerObservation(t *testing.T) {
	texts := map[string]string{"report": "经营摘要 收入：120.00 元"}
	hashes := map[string]string{"report": strings.Repeat("a", 64)}
	observation, issue := extractProjectEndpoint(
		officeProjectEndpoint{DeliverableID: "report", Pattern: `收入[:：]\s*([0-9.]+)`},
		texts,
		hashes,
	)
	if issue != "" || observation.Value != "120.00" || observation.SHA256 != hashes["report"] {
		t.Fatalf("unexpected independent observation: %#v issue=%s", observation, issue)
	}
}

func TestSemanticNormalizationRepairsPDFGlyphCompatibilityAndCJKSpacing(t *testing.T) {
	actual := normalizeSemanticText("⻔ 诊 收 ⼊ ： 120 元 ； 客戶⻛险与营收增⻓ ： 10.67% 。")
	if actual != "门诊收入:120元;客户风险与营收增长:10.67%。" {
		t.Fatalf("unexpected normalized semantic text: %q", actual)
	}
}

func TestExactTextConsistencyUsesTheSameOfficeSemanticNormalization(t *testing.T) {
	equal, err := consistencyValuesEqual(
		"exact_text",
		json.RawMessage(`"建立看板，并复盘；按期关闭。"`),
		json.RawMessage(`"建立看板,并复盘;按期关闭。"`),
	)
	if err != nil || !equal {
		t.Fatalf("visually equivalent Office punctuation must compare equal: equal=%v err=%v", equal, err)
	}
}

func TestCollectPDFFormValuesUsesOnlyCommittedFieldValues(t *testing.T) {
	document := map[string]any{"forms": []any{map[string]any{"textfield": []any{
		map[string]any{"name": "name", "value": "Li Ming", "altname": "Name"},
		map[string]any{"name": "empty", "value": ""},
		map[string]any{"name": "amount", "value": "12800.00"},
	}}}}
	values := []string{}
	collectPDFFormValues(document, &values)
	sort.Strings(values)
	if got, want := strings.Join(values, ","), "amount=12800.00,name=Li Ming"; got != want {
		t.Fatalf("unexpected form values: got %q want %q", got, want)
	}
}

func TestMarkItDownSourceFormatNormalization(t *testing.T) {
	if normalizedProjectSourceFormat("scan.png") != "image" || normalizedProjectSourceFormat("book.epub") != "other" || normalizedProjectSourceFormat("table.xlsx") != "xlsx" {
		t.Fatal("MarkItDown source format normalization diverged from the cloud summary contract")
	}
}

func TestAdaptiveSlideCompositionUsesFreeRegionAndPreservesAspect(t *testing.T) {
	occupied := []officeRect{
		{X: 40, Y: 35, Width: 410, Height: 180},
		{X: 40, Y: 250, Width: 410, Height: 230},
	}
	bounds, err := solveSlideVisualBounds(960, 540, 1.5, "product", "balanced", "left_to_right", occupied)
	if err != nil {
		t.Fatal(err)
	}
	if bounds.X < 0.45 {
		t.Fatalf("expected the image solver to use the unoccupied right side, got %+v", bounds)
	}
	if ratio := (bounds.Width * 960) / (bounds.Height * 540); ratio < 1.49 || ratio > 1.51 {
		t.Fatalf("image aspect was not preserved: %.4f", ratio)
	}
	for _, used := range occupied {
		placed := officeRect{X: bounds.X * 960, Y: bounds.Y * 540, Width: bounds.Width * 960, Height: bounds.Height * 540}
		if rectIntersectionRatio(placed, used) > 0.001 {
			t.Fatalf("adaptive image overlaps existing content: placement=%+v used=%+v", placed, used)
		}
	}
}

func TestAdaptiveSlideCompositionFailsInsteadOfOverlayingDenseSlide(t *testing.T) {
	_, err := solveSlideVisualBounds(960, 540, 1.5, "product", "high", "left_to_right", []officeRect{{X: 0, Y: 0, Width: 960, Height: 540}})
	if err == nil || !strings.Contains(err.Error(), "split the page") {
		t.Fatalf("dense slide must fail with a deterministic split instruction, got %v", err)
	}
}

func TestVisualMarkerAndWorkbookAnchorAreStable(t *testing.T) {
	placementID := stableVisualPlacementID("presentation", "2|asset-12345678")
	marker := visualMarker("asset-12345678", placementID, "")
	parsed, ok := parseOfficeVisualMarker("product photo: " + marker)
	if !ok || parsed.AssetID != "asset-12345678" || parsed.PlacementID != placementID {
		t.Fatalf("stable visual marker did not round-trip: marker=%q parsed=%+v", marker, parsed)
	}
	fromCol, fromRow, toCol, toRow := solveWorkbookVisualAnchor(8, 20, 1.8, 0)
	if fromCol != 1 || fromRow <= 20 || toCol > 8 || toCol <= fromCol || toRow <= fromRow {
		t.Fatalf("workbook visual should be a full-width appendix below the used range: %d,%d:%d,%d", fromCol, fromRow, toCol, toRow)
	}
}

func TestRenderedVisualReadbackFindsExactPagePlacement(t *testing.T) {
	root := t.TempDir()
	assetPath := filepath.Join(root, "asset.png")
	renderPath := filepath.Join(root, "page.png")
	asset := image.NewRGBA(image.Rect(0, 0, 120, 80))
	for y := 0; y < 80; y++ {
		for x := 0; x < 120; x++ {
			asset.Set(x, y, color.RGBA{R: uint8(40 + x), G: uint8(30 + y*2), B: uint8((x + y) % 180), A: 255})
		}
	}
	assetFile, err := os.Create(assetPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(assetFile, asset); err != nil {
		t.Fatal(err)
	}
	_ = assetFile.Close()
	page := image.NewRGBA(image.Rect(0, 0, 600, 400))
	for y := 0; y < 400; y++ {
		for x := 0; x < 600; x++ {
			page.Set(x, y, color.White)
		}
	}
	for y := 0; y < 160; y++ {
		for x := 0; x < 240; x++ {
			page.Set(300+x, 120+y, asset.At(x*120/240, y*80/160))
		}
	}
	renderFile, err := os.Create(renderPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(renderFile, page); err != nil {
		t.Fatal(err)
	}
	_ = renderFile.Close()
	score, matched := findVisualAssetInRender(assetPath, renderPath, &officeNormalizedRect{X: 0.5, Y: 0.3, Width: 0.4, Height: 0.4})
	if !matched || score < 0.98 {
		t.Fatalf("page-level visual readback did not find the exact placement: score=%.4f matched=%v", score, matched)
	}
}

func TestPaidGradeWordSpillPageIsAReleaseBlocker(t *testing.T) {
	project := contentVisualOfficeProjectForTest()
	project.QualityPolicy = &officeQualityPolicy{RequirePaidGradeVisuals: true}
	issues := paidGradePDFLayoutIssues(project, "report-pdf", "report", "docx", 2, []int{2}, []int{2})
	if len(issues) != 1 || issues[0].Code != "quality.document_sparse_layout" || !strings.Contains(issues[0].Message, "[2]") {
		t.Fatalf("Word spill page must block paid-grade delivery: %#v", issues)
	}
}

func TestPaidGradeWordAllowsOnlyExplicitFinalVisualAppendix(t *testing.T) {
	project := contentVisualOfficeProjectForTest()
	project.QualityPolicy = &officeQualityPolicy{RequirePaidGradeVisuals: true}
	for index := range project.ContentVisualPlan.Layouts {
		layout := &project.ContentVisualPlan.Layouts[index]
		if layout.DeliverableID != "report" {
			continue
		}
		layout.Blocks = append(layout.Blocks, officeLayoutBlock{
			BlockID: "visual-appendix", SectionRef: layout.Blocks[0].SectionRef,
			Kind: "appendix", LayoutRole: "visual-appendix", VisualForm: "image",
			AssetRefs: []string{"asset-evidence"}, AllowSparse: true,
		})
	}
	if issues := paidGradePDFLayoutIssues(project, "report-pdf", "report", "docx", 3, []int{3}, []int{3}); len(issues) != 0 {
		t.Fatalf("an explicit final visual appendix may use an airy evidence layout: %#v", issues)
	}
	if issues := paidGradePDFLayoutIssues(project, "report-pdf", "report", "docx", 3, []int{2}, []int{2}); len(issues) != 1 {
		t.Fatalf("a normal Word page must not inherit the appendix exemption: %#v", issues)
	}
}

func TestVisualRenderReceiptRejectsUnreadableDashboardScreenshot(t *testing.T) {
	root := t.TempDir()
	renderDir := filepath.Join(root, "renders", "report-pdf")
	if err := os.MkdirAll(renderDir, 0o755); err != nil {
		t.Fatal(err)
	}
	assetPath := filepath.Join(root, "dashboard.png")
	renderPath := filepath.Join(renderDir, "page-1.png")
	asset := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	page := image.NewRGBA(image.Rect(0, 0, 900, 1270))
	for y := 0; y < 1270; y++ {
		for x := 0; x < 900; x++ {
			page.Set(x, y, color.White)
		}
	}
	for _, item := range []struct {
		path string
		img  image.Image
	}{{assetPath, asset}, {renderPath, page}} {
		file, err := os.Create(item.path)
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(file, item.img); err != nil {
			file.Close()
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
	}
	project := minimalOfficeProjectForTest()
	project.Deliverables = append(project.Deliverables, officeProjectDeliverable{DeliverableID: "report-pdf", Format: "pdf", DerivedFrom: "report", Path: "report.pdf"})
	receipt := visualRenderReceipt(project, "report", officePlannedVisual{AssetID: "dashboard", SlideNumber: 1}, officeVisualAsset{Role: "screenshot"}, "docx", officeNormalizedRect{Width: 0.25, Height: 0.12}, assetPath, "", filepath.Join(root, "renders"), "")
	if readable, ok := receipt["readable"].(bool); !ok || readable {
		t.Fatalf("small dashboard screenshot must fail readability: %#v", receipt)
	}
}

func TestPresentationVisualFormReadbackRejectsCardDeckMasqueradingAsRiskMatrix(t *testing.T) {
	slide := officeCLINode{Type: "slide", Children: []officeCLINode{
		{Type: "shape", Text: "事实", Format: map[string]any{"x": "40pt", "y": "200pt", "width": "160pt", "height": "60pt", "fill": "accent1", "geometry": "roundRect"}},
		{Type: "shape", Text: "风险", Format: map[string]any{"x": "250pt", "y": "200pt", "width": "160pt", "height": "60pt", "fill": "accent2", "geometry": "roundRect"}},
		{Type: "shape", Text: "行动", Format: map[string]any{"x": "460pt", "y": "200pt", "width": "160pt", "height": "60pt", "fill": "accent3", "geometry": "roundRect"}},
	}}
	matched, _ := presentationVisualFormMatches(slide, "risk_matrix")
	if matched {
		t.Fatal("three cards in one row must not satisfy a risk-matrix claim")
	}
}

func TestPresentationVisualFormReadbackAcceptsEditableRiskMatrixAndDecisionChain(t *testing.T) {
	risk := officeCLINode{Type: "slide", Children: []officeCLINode{
		{Type: "shape", Text: "高影响 / 高概率", Format: map[string]any{"x": "80pt", "y": "150pt", "width": "250pt", "height": "100pt", "fill": "#FEE2E2", "geometry": "rect"}},
		{Type: "shape", Text: "高影响 / 低概率", Format: map[string]any{"x": "350pt", "y": "150pt", "width": "250pt", "height": "100pt", "fill": "#FFEDD5", "geometry": "rect"}},
		{Type: "shape", Text: "低影响 / 高概率", Format: map[string]any{"x": "80pt", "y": "270pt", "width": "250pt", "height": "100pt", "fill": "#FEF3C7", "geometry": "rect"}},
		{Type: "shape", Text: "低影响 / 低概率", Format: map[string]any{"x": "350pt", "y": "270pt", "width": "250pt", "height": "100pt", "fill": "#DCFCE7", "geometry": "rect"}},
	}}
	if matched, reason := presentationVisualFormMatches(risk, "risk_matrix"); !matched {
		t.Fatalf("editable 2x2 risk matrix should pass: %s", reason)
	}

	decision := officeCLINode{Type: "slide", Children: []officeCLINode{
		{Type: "shape", Text: "事实", Format: map[string]any{"geometry": "rightArrow"}},
		{Type: "shape", Text: "判断", Format: map[string]any{"geometry": "chevron"}},
		{Type: "shape", Text: "行动", Format: map[string]any{"geometry": "rightArrow"}},
	}}
	if matched, reason := presentationVisualFormMatches(decision, "decision_contract"); !matched {
		t.Fatalf("three directional stages should pass: %s", reason)
	}
}

func TestPresentationVisualFormReadbackAcceptsTrendAndResponsibilityMatrix(t *testing.T) {
	trend := officeCLINode{Type: "slide", Children: []officeCLINode{{
		Type: "chart", Children: []officeCLINode{{Type: "series"}, {Type: "series"}},
	}}}
	if matched, reason := presentationVisualFormMatches(trend, "trend"); !matched {
		t.Fatalf("editable two-series trend chart should pass: %s", reason)
	}

	children := []officeCLINode{}
	for row, y := range []string{"120pt", "180pt"} {
		for column, x := range []string{"50pt", "150pt", "350pt", "500pt"} {
			children = append(children, officeCLINode{
				Type: "shape", Text: fmt.Sprintf("R%dC%d", row, column),
				Format: map[string]any{"x": x, "y": y, "width": "80pt", "height": "45pt", "fill": "#F8FAFC"},
			})
		}
	}
	matrix := officeCLINode{Type: "slide", Children: children}
	if matched, reason := presentationVisualFormMatches(matrix, "responsibility_matrix"); !matched {
		t.Fatalf("editable four-column responsibility matrix should pass: %s", reason)
	}
}

func TestEnterpriseVisualLibraryPromotesAndReattachesApprovedAsset(t *testing.T) {
	root := t.TempDir()
	library := filepath.Join(root, "enterprise-visual-library")
	assetPath := filepath.Join(root, "product.png")
	imageData := image.NewRGBA(image.Rect(0, 0, 80, 50))
	for y := 0; y < 50; y++ {
		for x := 0; x < 80; x++ {
			imageData.Set(x, y, color.RGBA{R: uint8(30 + x), G: uint8(80 + y), B: 130, A: 255})
		}
	}
	assetFile, err := os.Create(assetPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(assetFile, imageData); err != nil {
		t.Fatal(err)
	}
	_ = assetFile.Close()
	assetHash, err := fileSHA256(assetPath)
	if err != nil {
		t.Fatal(err)
	}
	project := contentVisualOfficeProjectForTest()
	one := 1
	project.Goal.VisualAssetEngineVersion = &one
	project.Goal.AdaptiveCompositionVersion = &one
	project.ContentVisualPlan.Layouts[0].LayoutIntent.CompositionDrivers = []string{"subject_focus", "text_safe_area", "reading_order", "density_budget", "brand_profile"}
	project.ContentVisualPlan.Layouts[0].Blocks[0].AssetRefs = []string{"asset-product-1"}
	project.ContentVisualPlan.Layouts[0].Blocks[0].AssetPurpose = "support the management conclusion with the approved product visual"
	width, height := 80, 50
	project.VisualAssets = []officeVisualAsset{{
		AssetID: "asset-product-1", SourceRef: "source-1", Path: "product.png", SHA256: assetHash,
		MediaKind: "raster", Role: "product", AssetClass: "business_media", ApprovalStatus: "candidate",
		SourceLocator: "standalone:product.png", PixelWidth: &width, PixelHeight: &height,
		Orientation: "landscape", Background: "mixed", Subject: "product",
		FocalPoint: &officeNormalizedPoint{X: 0.5, Y: 0.5, Confidence: 0.9},
	}}
	projectPath := filepath.Join(root, "project.json")
	if err := writeJSONFileAtomic(projectPath, project); err != nil {
		t.Fatal(err)
	}
	if err := visualLibraryPromoteCommand([]string{projectPath, "--asset", "asset-product-1", "--scope", "company", "--confirmed-by-user", "--library-dir", library}); err != nil {
		t.Fatal(err)
	}
	catalog, err := readVisualLibraryCatalog(library)
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog.Assets) != 1 || catalog.Assets[0].AssetID != "asset-product-1" || catalog.Assets[0].SHA256 != assetHash {
		t.Fatalf("approved visual was not persisted correctly: %#v", catalog)
	}
	intake := minimalOfficeProjectForTest()
	intake.Goal.ProjectPhase = "intake"
	intake.Templates = nil
	intake.Deliverables[0].TemplateID = ""
	intakePath := filepath.Join(root, "intake.json")
	attachedPath := filepath.Join(root, "intake-with-assets.json")
	if err := writeJSONFileAtomic(intakePath, intake); err != nil {
		t.Fatal(err)
	}
	if err := visualLibraryAttachCommand([]string{intakePath, "--asset", "asset-product-1", "--out", attachedPath, "--library-dir", library}); err != nil {
		t.Fatal(err)
	}
	attached, _, err := readOfficeProject(attachedPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(attached.VisualAssets) != 1 || attached.VisualAssets[0].ApprovalStatus != "approved" || attached.VisualAssets[0].AssetID != "asset-product-1" {
		t.Fatalf("approved visual was not attached to the next OfficeProject: %#v", attached.VisualAssets)
	}
	if attached.VisualAssets[0].NormalizedPath != "" || attached.VisualAssets[0].NormalizedSHA256 != "" {
		t.Fatalf("asset without a normalized blob must not receive a synthetic normalized path: %#v", attached.VisualAssets[0])
	}
	attachedAssetPath := resolveProjectPath(root, attached.VisualAssets[0].Path)
	if hash, err := fileSHA256(attachedAssetPath); err != nil || hash != assetHash {
		t.Fatalf("attached visual failed integrity readback: hash=%s err=%v", hash, err)
	}
}
