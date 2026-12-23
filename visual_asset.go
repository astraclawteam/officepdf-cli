package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"

	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

const maxVisualAssetPixels = 60_000_000

type visualAssetPoint struct {
	X          float64 `json:"x"`
	Y          float64 `json:"y"`
	Confidence float64 `json:"confidence"`
}

type visualAssetRect struct {
	X          float64 `json:"x"`
	Y          float64 `json:"y"`
	Width      float64 `json:"width"`
	Height     float64 `json:"height"`
	Confidence float64 `json:"confidence"`
}

type visualAssetAnalysis struct {
	SHA256                string               `json:"sha256"`
	NormalizedPath        string               `json:"normalizedPath,omitempty"`
	NormalizedSHA         string               `json:"normalizedSha256,omitempty"`
	PixelWidth            int                  `json:"pixelWidth"`
	PixelHeight           int                  `json:"pixelHeight"`
	NormalizedPixelWidth  int                  `json:"normalizedPixelWidth"`
	NormalizedPixelHeight int                  `json:"normalizedPixelHeight"`
	Orientation           string               `json:"orientation"`
	Background            string               `json:"background"`
	Subject               string               `json:"subject"`
	FocalPoint            visualAssetPoint     `json:"focalPoint"`
	TextSafeRegions       []visualAssetRect    `json:"textSafeRegions"`
	Operations            []string             `json:"operations,omitempty"`
	Variants              []visualAssetVariant `json:"variants,omitempty"`
	Quality               visualAssetQuality   `json:"quality"`
	PreferredOnLight      string               `json:"preferredOnLight,omitempty"`
	PreferredOnDark       string               `json:"preferredOnDark,omitempty"`
}

type visualAssetVariant struct {
	VariantID   string   `json:"variantId"`
	Path        string   `json:"path"`
	SHA256      string   `json:"sha256"`
	Purpose     string   `json:"purpose"`
	AspectRatio string   `json:"aspectRatio,omitempty"`
	Background  string   `json:"background,omitempty"`
	PixelWidth  int      `json:"pixelWidth"`
	PixelHeight int      `json:"pixelHeight"`
	Operations  []string `json:"operations"`
}

type visualAssetQuality struct {
	SharpnessScore            float64  `json:"sharpnessScore"`
	MinimumRecommendedWidth   int      `json:"minimumRecommendedWidth"`
	MinimumRecommendedHeight  int      `json:"minimumRecommendedHeight"`
	LowResolution             bool     `json:"lowResolution"`
	BackgroundCutoutAvailable bool     `json:"backgroundCutoutAvailable"`
	RiskCodes                 []string `json:"riskCodes"`
}

func visualAssetProcessCommand(args []string) error {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return errors.New(commandUsage("visual-asset-process"))
	}
	input, err := filepath.Abs(args[0])
	if err != nil {
		return err
	}
	output, variantsDir, role, background, temperature := "", "", "unknown", "auto", ""
	force, confirmed := false, false
	for index := 1; index < len(args); index++ {
		switch args[index] {
		case "--out":
			if index+1 >= len(args) {
				return errors.New("--out requires a path")
			}
			index++
			output = args[index]
		case "--role":
			if index+1 >= len(args) {
				return errors.New("--role requires a value")
			}
			index++
			role = args[index]
		case "--variants-dir":
			if index+1 >= len(args) {
				return errors.New("--variants-dir requires a path")
			}
			index++
			variantsDir = args[index]
		case "--background":
			if index+1 >= len(args) {
				return errors.New("--background requires auto, transparent, light, dark, or both")
			}
			index++
			background = args[index]
		case "--color-temperature":
			if index+1 >= len(args) {
				return errors.New("--color-temperature requires neutral, warm, or cool")
			}
			index++
			temperature = args[index]
		case "--confirmed-by-user":
			confirmed = true
		case "--force":
			force = true
		default:
			return fmt.Errorf("unsupported visual-asset-process option: %s", args[index])
		}
	}
	validRoles := map[string]bool{
		"logo": true, "product": true, "team": true, "screenshot": true,
		"case_photo": true, "icon": true, "evidence": true, "decorative": true, "unknown": true,
	}
	if !validRoles[role] {
		return fmt.Errorf("unsupported visual asset role: %s", role)
	}
	if !map[string]bool{"auto": true, "transparent": true, "light": true, "dark": true, "both": true}[background] {
		return fmt.Errorf("unsupported visual background: %s", background)
	}
	if temperature != "" && !map[string]bool{"neutral": true, "warm": true, "cool": true}[temperature] {
		return fmt.Errorf("unsupported visual color temperature: %s", temperature)
	}
	if temperature != "" && !confirmed {
		return errors.New("--color-temperature requires --confirmed-by-user because it changes approved visual appearance")
	}
	analysis, normalized, err := analyzeVisualAsset(input, role)
	if err != nil {
		return err
	}
	if temperature != "" && temperature != "neutral" {
		normalized = harmonizeVisualTemperature(normalized, temperature)
		analysis.Operations = append(analysis.Operations, "harmonize_color_temperature")
	}
	if output != "" {
		absoluteOut, err := filepath.Abs(output)
		if err != nil {
			return err
		}
		if !force {
			if _, err := os.Stat(absoluteOut); err == nil {
				return fmt.Errorf("output already exists: %s", absoluteOut)
			} else if !os.IsNotExist(err) {
				return err
			}
		}
		digest, err := writeVisualPNGAtomic(absoluteOut, normalized, force)
		if err != nil {
			return err
		}
		analysis.NormalizedPath = absoluteOut
		analysis.NormalizedSHA = digest
	}
	if variantsDir != "" {
		absoluteVariants, err := filepath.Abs(variantsDir)
		if err != nil {
			return err
		}
		variants, onLight, onDark, err := generateVisualVariants(normalized, analysis, role, background, absoluteVariants, force)
		if err != nil {
			return err
		}
		analysis.Variants = variants
		analysis.PreferredOnLight = onLight
		analysis.PreferredOnDark = onDark
	}
	writeJSON(os.Stdout, result{"ok": true, "operation": "visual-asset-process", "analysis": analysis})
	return nil
}

func analyzeVisualAsset(path, role string) (visualAssetAnalysis, image.Image, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return visualAssetAnalysis{}, nil, err
	}
	digest := sha256.Sum256(body)
	file, err := os.Open(path)
	if err != nil {
		return visualAssetAnalysis{}, nil, err
	}
	config, _, err := image.DecodeConfig(file)
	_ = file.Close()
	if err != nil {
		return visualAssetAnalysis{}, nil, fmt.Errorf("unsupported or damaged raster image: %w", err)
	}
	if config.Width < 1 || config.Height < 1 || config.Width > 100_000 || config.Height > 100_000 || int64(config.Width)*int64(config.Height) > maxVisualAssetPixels {
		return visualAssetAnalysis{}, nil, fmt.Errorf("image dimensions exceed the local visual-asset safety limit: %dx%d", config.Width, config.Height)
	}
	file, err = os.Open(path)
	if err != nil {
		return visualAssetAnalysis{}, nil, err
	}
	decoded, _, err := image.Decode(file)
	_ = file.Close()
	if err != nil {
		return visualAssetAnalysis{}, nil, err
	}
	bounds := decoded.Bounds()
	background, reference := classifyVisualBackground(decoded)
	content := detectVisualContentBounds(decoded, reference, background)
	if content.Empty() {
		content = bounds
	}
	operations := []string{}
	removedRatio := 1 - float64(content.Dx()*content.Dy())/float64(bounds.Dx()*bounds.Dy())
	if removedRatio >= 0.035 && background != "mixed" {
		operations = append(operations, "trim_border", "remove_outer_whitespace")
	} else {
		// Ambiguous or negligible borders are preserved. The normalized copy is
		// allowed to change pixels only when the operation receipt says it did.
		content = bounds
	}
	if role == "screenshot" {
		if framed, ok := detectScreenshotWindowBounds(decoded, content, reference); ok {
			content = framed
			operations = append(operations, "remove_window_frame")
		}
	}
	subject := map[string]string{
		"logo": "logo", "product": "product", "team": "person", "screenshot": "interface", "case_photo": "scene",
	}[role]
	if subject == "" {
		subject = "unknown"
	}
	normalized := cropVisualImage(decoded, content)
	normalizedBackground, normalizedReference := classifyVisualBackground(normalized)
	focal := detectVisualFocalPoint(decoded, reference)
	safe := detectTextSafeRegions(decoded, reference)
	quality := analyzeVisualQuality(normalized, role, normalizedBackground, normalizedReference)
	return visualAssetAnalysis{
		SHA256: hex.EncodeToString(digest[:]), PixelWidth: bounds.Dx(), PixelHeight: bounds.Dy(),
		NormalizedPixelWidth: normalized.Bounds().Dx(), NormalizedPixelHeight: normalized.Bounds().Dy(),
		Orientation: visualOrientation(bounds.Dx(), bounds.Dy()), Background: background, Subject: subject,
		FocalPoint: focal, TextSafeRegions: safe, Operations: operations, Quality: quality,
	}, normalized, nil
}

func visualOrientation(width, height int) string {
	ratio := float64(width) / float64(height)
	if ratio >= 1.1 {
		return "landscape"
	}
	if ratio <= 0.9 {
		return "portrait"
	}
	return "square"
}

func classifyVisualBackground(source image.Image) (string, color.NRGBA) {
	bounds := source.Bounds()
	step := max(1, max(bounds.Dx(), bounds.Dy())/256)
	values := []color.NRGBA{}
	transparent := 0
	for x := bounds.Min.X; x < bounds.Max.X; x += step {
		for _, y := range []int{bounds.Min.Y, bounds.Max.Y - 1} {
			pixel := color.NRGBAModel.Convert(source.At(x, y)).(color.NRGBA)
			values = append(values, pixel)
			if pixel.A < 32 {
				transparent++
			}
		}
	}
	for y := bounds.Min.Y; y < bounds.Max.Y; y += step {
		for _, x := range []int{bounds.Min.X, bounds.Max.X - 1} {
			pixel := color.NRGBAModel.Convert(source.At(x, y)).(color.NRGBA)
			values = append(values, pixel)
			if pixel.A < 32 {
				transparent++
			}
		}
	}
	if len(values) == 0 {
		return "unknown", color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	}
	var red, green, blue, luminance, squared float64
	for _, pixel := range values {
		red += float64(pixel.R)
		green += float64(pixel.G)
		blue += float64(pixel.B)
		level := visualLuminance(pixel)
		luminance += level
		squared += level * level
	}
	count := float64(len(values))
	mean := luminance / count
	deviation := math.Sqrt(math.Max(0, squared/count-mean*mean))
	reference := color.NRGBA{R: uint8(red / count), G: uint8(green / count), B: uint8(blue / count), A: 255}
	if float64(transparent)/count >= 0.2 {
		return "transparent", reference
	}
	if deviation > 38 {
		return "mixed", reference
	}
	if mean >= 205 {
		return "light", reference
	}
	if mean <= 60 {
		return "dark", reference
	}
	return "mixed", reference
}

func detectVisualContentBounds(source image.Image, reference color.NRGBA, background string) image.Rectangle {
	bounds := source.Bounds()
	step := max(1, max(bounds.Dx(), bounds.Dy())/1000)
	left, top, right, bottom := bounds.Max.X, bounds.Max.Y, bounds.Min.X, bounds.Min.Y
	found := false
	threshold := 62.0
	if background == "mixed" {
		threshold = 92
	}
	for y := bounds.Min.Y; y < bounds.Max.Y; y += step {
		for x := bounds.Min.X; x < bounds.Max.X; x += step {
			pixel := color.NRGBAModel.Convert(source.At(x, y)).(color.NRGBA)
			if pixel.A < 24 || visualColorDistance(pixel, reference) <= threshold {
				continue
			}
			found = true
			left, top = min(left, x), min(top, y)
			right, bottom = max(right, x+step), max(bottom, y+step)
		}
	}
	if !found {
		return bounds
	}
	padding := max(2, max(bounds.Dx(), bounds.Dy())/200)
	return image.Rect(max(bounds.Min.X, left-padding), max(bounds.Min.Y, top-padding), min(bounds.Max.X, right+padding), min(bounds.Max.Y, bottom+padding))
}

func detectVisualFocalPoint(source image.Image, reference color.NRGBA) visualAssetPoint {
	bounds := source.Bounds()
	step := max(1, max(bounds.Dx(), bounds.Dy())/256)
	var total, weightedX, weightedY float64
	for y := bounds.Min.Y; y < bounds.Max.Y; y += step {
		for x := bounds.Min.X; x < bounds.Max.X; x += step {
			pixel := color.NRGBAModel.Convert(source.At(x, y)).(color.NRGBA)
			weight := visualColorDistance(pixel, reference) + 0.25*math.Abs(visualLuminance(pixel)-128)
			if pixel.A < 32 {
				weight = 0
			}
			total += weight
			weightedX += float64(x-bounds.Min.X) * weight
			weightedY += float64(y-bounds.Min.Y) * weight
		}
	}
	if total == 0 {
		return visualAssetPoint{X: 0.5, Y: 0.5, Confidence: 0}
	}
	return visualAssetPoint{
		X:          roundVisual(weightedX/total/float64(bounds.Dx()), 4),
		Y:          roundVisual(weightedY/total/float64(bounds.Dy()), 4),
		Confidence: 0.65,
	}
}

func detectTextSafeRegions(source image.Image, reference color.NRGBA) []visualAssetRect {
	candidates := []visualAssetRect{
		{X: 0.04, Y: 0.08, Width: 0.34, Height: 0.84},
		{X: 0.62, Y: 0.08, Width: 0.34, Height: 0.84},
		{X: 0.08, Y: 0.04, Width: 0.84, Height: 0.28},
		{X: 0.08, Y: 0.68, Width: 0.84, Height: 0.28},
	}
	bounds := source.Bounds()
	for index := range candidates {
		region := candidates[index]
		left := bounds.Min.X + int(region.X*float64(bounds.Dx()))
		top := bounds.Min.Y + int(region.Y*float64(bounds.Dy()))
		right := bounds.Min.X + int((region.X+region.Width)*float64(bounds.Dx()))
		bottom := bounds.Min.Y + int((region.Y+region.Height)*float64(bounds.Dy()))
		step := max(1, max(right-left, bottom-top)/80)
		occupied, samples := 0, 0
		for y := top; y < bottom; y += step {
			for x := left; x < right; x += step {
				pixel := color.NRGBAModel.Convert(source.At(x, y)).(color.NRGBA)
				if pixel.A >= 32 && visualColorDistance(pixel, reference) > 55 {
					occupied++
				}
				samples++
			}
		}
		region.Confidence = roundVisual(math.Max(0, 1-float64(occupied)/float64(max(1, samples))), 4)
		candidates[index] = region
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].Confidence > candidates[j].Confidence })
	result := []visualAssetRect{}
	for _, candidate := range candidates {
		if candidate.Confidence >= 0.68 {
			result = append(result, candidate)
		}
		if len(result) == 2 {
			break
		}
	}
	return result
}

func cropVisualImage(source image.Image, bounds image.Rectangle) image.Image {
	target := image.NewNRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	for y := 0; y < bounds.Dy(); y++ {
		for x := 0; x < bounds.Dx(); x++ {
			target.Set(x, y, source.At(bounds.Min.X+x, bounds.Min.Y+y))
		}
	}
	return target
}

func writeVisualPNGAtomic(path string, source image.Image, force bool) (string, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	if !force {
		if _, err := os.Stat(path); err == nil {
			return "", fmt.Errorf("output already exists: %s", path)
		} else if !os.IsNotExist(err) {
			return "", err
		}
	}
	temporary, err := os.CreateTemp(filepath.Dir(path), ".visual-asset-*.png")
	if err != nil {
		return "", err
	}
	temporaryName := temporary.Name()
	committed := false
	defer func() {
		_ = temporary.Close()
		if !committed {
			_ = os.Remove(temporaryName)
		}
	}()
	if err := png.Encode(temporary, source); err != nil {
		return "", err
	}
	if err := temporary.Sync(); err != nil {
		return "", err
	}
	if err := temporary.Close(); err != nil {
		return "", err
	}
	if force {
		_ = os.Remove(path)
	}
	if err := os.Rename(temporaryName, path); err != nil {
		return "", err
	}
	committed = true
	body, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(body)
	return hex.EncodeToString(digest[:]), nil
}

func detectScreenshotWindowBounds(source image.Image, content image.Rectangle, reference color.NRGBA) (image.Rectangle, bool) {
	if content.Dx() < 160 || content.Dy() < 100 {
		return content, false
	}
	result := content
	maxPeel := max(1, min(content.Dx(), content.Dy())/120)
	for index := 0; index < maxPeel && result.Dx() > 120 && result.Dy() > 80; index++ {
		changed := false
		if visualEdgeLineScore(source, result, "top", reference) >= 0.96 {
			result.Min.Y++
			changed = true
		}
		if visualEdgeLineScore(source, result, "bottom", reference) >= 0.96 {
			result.Max.Y--
			changed = true
		}
		if visualEdgeLineScore(source, result, "left", reference) >= 0.96 {
			result.Min.X++
			changed = true
		}
		if visualEdgeLineScore(source, result, "right", reference) >= 0.96 {
			result.Max.X--
			changed = true
		}
		if !changed {
			break
		}
	}
	removed := 1 - float64(result.Dx()*result.Dy())/float64(content.Dx()*content.Dy())
	return result, removed >= 0.004 && removed <= 0.08
}

func visualEdgeLineScore(source image.Image, bounds image.Rectangle, edge string, reference color.NRGBA) float64 {
	step := max(1, max(bounds.Dx(), bounds.Dy())/320)
	matching, samples := 0, 0
	sample := func(x, y int) {
		pixel := color.NRGBAModel.Convert(source.At(x, y)).(color.NRGBA)
		if pixel.A < 32 || visualColorDistance(pixel, reference) <= 34 {
			matching++
		}
		samples++
	}
	switch edge {
	case "top":
		for x := bounds.Min.X; x < bounds.Max.X; x += step {
			sample(x, bounds.Min.Y)
		}
	case "bottom":
		for x := bounds.Min.X; x < bounds.Max.X; x += step {
			sample(x, bounds.Max.Y-1)
		}
	case "left":
		for y := bounds.Min.Y; y < bounds.Max.Y; y += step {
			sample(bounds.Min.X, y)
		}
	case "right":
		for y := bounds.Min.Y; y < bounds.Max.Y; y += step {
			sample(bounds.Max.X-1, y)
		}
	}
	return float64(matching) / float64(max(1, samples))
}

func analyzeVisualQuality(source image.Image, role, background string, reference color.NRGBA) visualAssetQuality {
	bounds := source.Bounds()
	step := max(1, max(bounds.Dx(), bounds.Dy())/320)
	difference, samples := 0.0, 0
	for y := bounds.Min.Y; y+step < bounds.Max.Y; y += step {
		for x := bounds.Min.X; x+step < bounds.Max.X; x += step {
			pixel := color.NRGBAModel.Convert(source.At(x, y)).(color.NRGBA)
			right := color.NRGBAModel.Convert(source.At(x+step, y)).(color.NRGBA)
			below := color.NRGBAModel.Convert(source.At(x, y+step)).(color.NRGBA)
			difference += visualColorDistance(pixel, right) + visualColorDistance(pixel, below)
			samples += 2
		}
	}
	sharpness := roundVisual(difference/float64(max(1, samples))/255, 4)
	minimumWidth, minimumHeight := 800, 600
	switch role {
	case "logo", "icon":
		minimumWidth, minimumHeight = 256, 128
	case "screenshot":
		minimumWidth, minimumHeight = 1280, 720
	case "product", "case_photo", "team":
		minimumWidth, minimumHeight = 1200, 800
	}
	lowResolution := bounds.Dx() < minimumWidth || bounds.Dy() < minimumHeight
	risks := []string{}
	if lowResolution {
		risks = append(risks, "low_resolution")
	}
	if sharpness < 0.045 {
		risks = append(risks, "low_sharpness")
	}
	_, cutoutAvailable := alphaCutoutVisual(source, reference, background)
	if !cutoutAvailable && (role == "logo" || role == "product") {
		risks = append(risks, "background_cutout_unavailable")
	}
	return visualAssetQuality{
		SharpnessScore: sharpness, MinimumRecommendedWidth: minimumWidth, MinimumRecommendedHeight: minimumHeight,
		LowResolution: lowResolution, BackgroundCutoutAvailable: cutoutAvailable, RiskCodes: risks,
	}
}

func generateVisualVariants(source image.Image, analysis visualAssetAnalysis, role, background, directory string, force bool) ([]visualAssetVariant, string, string, error) {
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return nil, "", "", err
	}
	variants := []visualAssetVariant{}
	write := func(id, purpose, aspect, targetBackground string, operations []string, value image.Image) error {
		path := filepath.Join(directory, id+".png")
		hash, err := writeVisualPNGAtomic(path, value, force)
		if err != nil {
			return err
		}
		bounds := value.Bounds()
		variants = append(variants, visualAssetVariant{
			VariantID: id, Path: path, SHA256: hash, Purpose: purpose, AspectRatio: aspect,
			Background: targetBackground, PixelWidth: bounds.Dx(), PixelHeight: bounds.Dy(), Operations: operations,
		})
		return nil
	}
	for _, target := range []struct {
		id, aspect string
		ratio      float64
	}{{"crop-square", "1:1", 1}, {"crop-standard", "4:3", 4.0 / 3}, {"crop-widescreen", "16:9", 16.0 / 9}} {
		cropped := cropVisualToAspect(source, target.ratio, analysis.FocalPoint)
		if err := write(target.id, "layout_crop", target.aspect, "transparent", []string{"crop_to_focal_point", "generate_crop_variants"}, cropped); err != nil {
			return nil, "", "", err
		}
	}
	cutout, available := alphaCutoutVisual(source, visualBackgroundReference(source), analysis.Background)
	allowCutout := role == "logo" || role == "product"
	if available && allowCutout && (background == "auto" || background == "transparent" || background == "both" || role == "logo" || role == "product") {
		if err := write("subject-transparent", "subject_cutout", "source", "transparent", []string{"background_cutout"}, cutout); err != nil {
			return nil, "", "", err
		}
	}
	base := source
	if available && allowCutout {
		base = cutout
	}
	opaqueOwnedBackground := !allowCutout && analysis.Background != "transparent"
	onLight, onDark := "", ""
	if background == "auto" || background == "light" || background == "both" || role == "logo" || (opaqueOwnedBackground && background == "dark") {
		light := compositeVisualBackground(base, color.NRGBA{R: 255, G: 255, B: 255, A: 255}, role == "logo")
		if err := write("on-light", "light_background", "source", "light", []string{"background_unify", "select_background_contrast_variant"}, light); err != nil {
			return nil, "", "", err
		}
		onLight = "on-light"
	}
	if background == "auto" || background == "dark" || background == "both" || role == "logo" {
		if opaqueOwnedBackground {
			// Opaque screenshots already own their background. Reusing the exact
			// light variant on dark pages avoids cutout halos and duplicate blobs.
			onDark = onLight
		} else {
			dark := compositeVisualBackground(base, color.NRGBA{R: 24, G: 32, B: 51, A: 255}, role == "logo")
			if err := write("on-dark", "dark_background", "source", "dark", []string{"background_unify", "select_background_contrast_variant"}, dark); err != nil {
				return nil, "", "", err
			}
			onDark = "on-dark"
		}
	}
	return variants, onLight, onDark, nil
}

func visualBackgroundReference(source image.Image) color.NRGBA {
	_, reference := classifyVisualBackground(source)
	return reference
}

func cropVisualToAspect(source image.Image, ratio float64, focal visualAssetPoint) image.Image {
	bounds := source.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	targetWidth, targetHeight := width, height
	if float64(width)/float64(max(1, height)) > ratio {
		targetWidth = max(1, int(float64(height)*ratio+0.5))
	} else {
		targetHeight = max(1, int(float64(width)/ratio+0.5))
	}
	centerX := bounds.Min.X + int(focal.X*float64(width))
	centerY := bounds.Min.Y + int(focal.Y*float64(height))
	left := min(bounds.Max.X-targetWidth, max(bounds.Min.X, centerX-targetWidth/2))
	top := min(bounds.Max.Y-targetHeight, max(bounds.Min.Y, centerY-targetHeight/2))
	return cropVisualImage(source, image.Rect(left, top, left+targetWidth, top+targetHeight))
}

func alphaCutoutVisual(source image.Image, reference color.NRGBA, background string) (image.Image, bool) {
	if background == "mixed" || background == "unknown" || background == "transparent" {
		return source, background == "transparent"
	}
	bounds := source.Bounds()
	target := image.NewNRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			target.SetNRGBA(x-bounds.Min.X, y-bounds.Min.Y, color.NRGBAModel.Convert(source.At(x, y)).(color.NRGBA))
		}
	}
	// Remove only edge-connected pixels. A global color-key erases legitimate
	// white or black regions inside products and logos, which makes the variant
	// unusable even though its file remains structurally valid.
	visited := make([]bool, bounds.Dx()*bounds.Dy())
	queue := make([]image.Point, 0, 2*(bounds.Dx()+bounds.Dy()))
	push := func(x, y int) {
		if x < 0 || y < 0 || x >= bounds.Dx() || y >= bounds.Dy() {
			return
		}
		index := y*bounds.Dx() + x
		if visited[index] {
			return
		}
		pixel := target.NRGBAAt(x, y)
		if pixel.A >= 32 && visualColorDistance(pixel, reference) > 42 {
			return
		}
		visited[index] = true
		queue = append(queue, image.Pt(x, y))
	}
	for x := 0; x < bounds.Dx(); x++ {
		push(x, 0)
		push(x, bounds.Dy()-1)
	}
	for y := 0; y < bounds.Dy(); y++ {
		push(0, y)
		push(bounds.Dx()-1, y)
	}
	removed := 0
	for head := 0; head < len(queue); head++ {
		point := queue[head]
		pixel := target.NRGBAAt(point.X, point.Y)
		pixel.A = 0
		target.SetNRGBA(point.X, point.Y, pixel)
		removed++
		push(point.X-1, point.Y)
		push(point.X+1, point.Y)
		push(point.X, point.Y-1)
		push(point.X, point.Y+1)
	}
	ratio := float64(removed) / float64(max(1, bounds.Dx()*bounds.Dy()))
	return target, ratio >= 0.04 && ratio <= 0.88
}

func compositeVisualBackground(source image.Image, background color.NRGBA, padded bool) image.Image {
	bounds := source.Bounds()
	padding := 0
	if padded {
		padding = max(4, max(bounds.Dx(), bounds.Dy())/24)
	}
	target := image.NewNRGBA(image.Rect(0, 0, bounds.Dx()+2*padding, bounds.Dy()+2*padding))
	draw.Draw(target, target.Bounds(), &image.Uniform{C: background}, image.Point{}, draw.Src)
	draw.Draw(target, image.Rect(padding, padding, padding+bounds.Dx(), padding+bounds.Dy()), source, bounds.Min, draw.Over)
	return target
}

func harmonizeVisualTemperature(source image.Image, mode string) image.Image {
	bounds := source.Bounds()
	target := image.NewNRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	redScale, blueScale := 1.0, 1.0
	if mode == "warm" {
		redScale, blueScale = 1.035, 0.965
	} else if mode == "cool" {
		redScale, blueScale = 0.97, 1.035
	}
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			pixel := color.NRGBAModel.Convert(source.At(x, y)).(color.NRGBA)
			pixel.R = uint8(min(255, int(float64(pixel.R)*redScale+0.5)))
			pixel.B = uint8(min(255, int(float64(pixel.B)*blueScale+0.5)))
			target.SetNRGBA(x-bounds.Min.X, y-bounds.Min.Y, pixel)
		}
	}
	return target
}

func visualLuminance(pixel color.NRGBA) float64 {
	return 0.2126*float64(pixel.R) + 0.7152*float64(pixel.G) + 0.0722*float64(pixel.B)
}

func visualColorDistance(left, right color.NRGBA) float64 {
	red := float64(left.R) - float64(right.R)
	green := float64(left.G) - float64(right.G)
	blue := float64(left.B) - float64(right.B)
	return math.Sqrt(red*red + green*green + blue*blue)
}

func roundVisual(value float64, places int) float64 {
	factor := math.Pow10(places)
	return math.Round(value*factor) / factor
}
