package main

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const officeVisualMarkerPrefix = "office-visual:v1;"

var officeCellRefPattern = regexp.MustCompile(`^\$?([A-Za-z]+)\$?([0-9]+)$`)

type officeVisualPlacement struct {
	PlacementID   string               `json:"placementId"`
	DeliverableID string               `json:"deliverableId"`
	AssetID       string               `json:"assetId"`
	Format        string               `json:"format"`
	Target        string               `json:"target"`
	ContentRole   string               `json:"contentRole"`
	AssetPurpose  string               `json:"assetPurpose,omitempty"`
	VariantID     string               `json:"variantId,omitempty"`
	SourceSHA256  string               `json:"sourceSha256"`
	Bounds        officeNormalizedRect `json:"bounds"`
	Solver        string               `json:"solver"`
	Source        string               `json:"source"`
}

type officeCLINode struct {
	Path     string          `json:"path"`
	Type     string          `json:"type"`
	Text     string          `json:"text,omitempty"`
	Format   map[string]any  `json:"format"`
	Children []officeCLINode `json:"children,omitempty"`
}

type officeCLIQueryEnvelope struct {
	Success bool `json:"success"`
	Data    struct {
		Matches int             `json:"matches"`
		Results []officeCLINode `json:"results"`
	} `json:"data"`
}

type officeRect struct {
	X      float64
	Y      float64
	Width  float64
	Height float64
}

type officeVisualGeometryIssue struct {
	Page        int      `json:"page"`
	Code        string   `json:"code"`
	Message     string   `json:"message"`
	ObjectPaths []string `json:"objectPaths,omitempty"`
}

// inspectOfficePresentationGeometry validates defects that raster occupancy
// cannot see: text-box overflow, object collision, undersized charts and
// distorted table rows. It is intentionally a technical gate, not a claim
// that the presentation has received human art direction.
func inspectOfficePresentationGeometry(officecli, path string) ([]officeVisualGeometryIssue, error) {
	slides, err := officeCLIQueryNodes(officecli, path, "slide")
	if err != nil {
		return nil, err
	}
	issues := []officeVisualGeometryIssue{}
	for index, slideRef := range slides {
		page := index + 1
		if matched := regexp.MustCompile(`(?i)/slide\[(\d+)\]`).FindStringSubmatch(slideRef.Path); len(matched) == 2 {
			if parsed, parseErr := strconv.Atoi(matched[1]); parseErr == nil {
				page = parsed
			}
		}
		slide, readErr := officeCLIGetNode(officecli, path, slideRef.Path, 2)
		if readErr != nil {
			return nil, readErr
		}
		nodes := slide.Children
		for _, node := range nodes {
			rect, ok := officeNodeRect(node)
			if !ok {
				continue
			}
			if rect.X < -1 || rect.Y < -1 || rect.X+rect.Width > 961 || rect.Y+rect.Height > 541 {
				issues = append(issues, officeVisualGeometryIssue{Page: page, Code: "object_outside_page", Message: "editable object extends beyond the slide canvas", ObjectPaths: []string{node.Path}})
			}
			typeName := strings.ToLower(strings.TrimSpace(node.Type))
			if (typeName == "shape" || typeName == "textbox") && strings.TrimSpace(node.Text) != "" && officeTextLikelyOverflows(node, rect) {
				issues = append(issues, officeVisualGeometryIssue{Page: page, Code: "text_overflow", Message: "text is unlikely to fit inside its editable text box", ObjectPaths: []string{node.Path}})
			}
			if typeName == "chart" && (rect.Width*rect.Height < 960*540*0.10 || rect.Width < 960*0.30 || rect.Height < 540*0.26) {
				issues = append(issues, officeVisualGeometryIssue{Page: page, Code: "chart_too_small", Message: "chart is too small to remain legible at presentation distance", ObjectPaths: []string{node.Path}})
			}
			if typeName == "table" {
				rows := intFromAny(node.Format["rows"])
				if rows > 0 && rect.Height/float64(rows) > 64 {
					issues = append(issues, officeVisualGeometryIssue{Page: page, Code: "table_row_distortion", Message: "table rows are stretched far beyond their content and weaken hierarchy", ObjectPaths: []string{node.Path}})
				}
			}
		}
		for first := 0; first < len(nodes); first++ {
			for second := first + 1; second < len(nodes); second++ {
				a, okA := officeNodeRect(nodes[first])
				b, okB := officeNodeRect(nodes[second])
				if !okA || !okB {
					continue
				}
				ratio := officeRectOverlapRatio(a, b)
				if ratio <= 0.08 || intentionalOfficeOverlay(nodes[first], nodes[second]) {
					continue
				}
				typeA, typeB := strings.ToLower(nodes[first].Type), strings.ToLower(nodes[second].Type)
				semanticCollision := (typeA == "chart" || typeA == "table") && (typeB == "chart" || typeB == "table")
				textCollision := strings.TrimSpace(nodes[first].Text) != "" && strings.TrimSpace(nodes[second].Text) != ""
				if semanticCollision || textCollision {
					issues = append(issues, officeVisualGeometryIssue{Page: page, Code: "object_overlap", Message: fmt.Sprintf("editable objects overlap %.0f%% of the smaller object", ratio*100), ObjectPaths: []string{nodes[first].Path, nodes[second].Path}})
				}
			}
		}
	}
	return issues, nil
}

func officeTextLikelyOverflows(node officeCLINode, rect officeRect) bool {
	autoFit := strings.ToLower(strings.TrimSpace(fmt.Sprint(node.Format["autoFit"])))
	if autoFit == "normal" || autoFit == "shapetofittext" || autoFit == "texttofitshape" {
		return false
	}
	fontSize, ok := officeLengthPoints(node.Format["size"])
	if !ok || fontSize <= 0 {
		fontSize = 14
	}
	lines := strings.Split(strings.ReplaceAll(node.Text, "\r\n", "\n"), "\n")
	requiredLines := 0
	for _, line := range lines {
		width := 0.0
		for _, character := range []rune(line) {
			if character >= 0x3400 && character <= 0x9fff {
				width += fontSize * 1.06
			} else if character == ' ' {
				width += fontSize * 0.30
			} else {
				width += fontSize * 0.56
			}
		}
		requiredLines += maxInt(1, int(math.Ceil(width/math.Max(1, rect.Width))))
	}
	return float64(requiredLines)*fontSize*1.18 > rect.Height*1.08
}

func officeRectOverlapRatio(a, b officeRect) float64 {
	width := math.Min(a.X+a.Width, b.X+b.Width) - math.Max(a.X, b.X)
	height := math.Min(a.Y+a.Height, b.Y+b.Height) - math.Max(a.Y, b.Y)
	if width <= 0 || height <= 0 {
		return 0
	}
	return width * height / math.Max(1, math.Min(a.Width*a.Height, b.Width*b.Height))
}

func intentionalOfficeOverlay(a, b officeCLINode) bool {
	// Chart annotations are authored as text overlays inside the chart region.
	for _, node := range []officeCLINode{a, b} {
		name := strings.ToLower(strings.TrimSpace(fmt.Sprint(node.Format["name"])))
		if strings.HasPrefix(name, "officecli-chart-annotation-") {
			return true
		}
	}
	// A text label on a filled background panel is a normal composition layer.
	if (strings.TrimSpace(a.Text) == "") != (strings.TrimSpace(b.Text) == "") {
		return true
	}
	return false
}

func intFromAny(value any) int {
	parsed, _ := strconv.Atoi(strings.TrimSpace(fmt.Sprint(value)))
	return parsed
}

type officePlannedVisual struct {
	AssetID      string
	PlacementID  string
	Target       string
	ContentRole  string
	AssetPurpose string
	SectionRef   string
	SlideNumber  int
}

type officeVisualMarker struct {
	AssetID     string
	PlacementID string
	VariantID   string
}

type officeVisualRelayoutCandidate struct {
	Name      string
	Bounds    officeNormalizedRect
	AssetPath string
	VariantID string
	Aspect    float64
}

func visualRelayoutBounds(x, y, width, aspect, slideWidth, slideHeight float64) officeNormalizedRect {
	if aspect <= 0 {
		aspect = 1
	}
	height := width * slideWidth / (aspect * slideHeight)
	if height > 0.76 {
		height = 0.76
		width = height * aspect * slideHeight / slideWidth
	}
	return officeNormalizedRect{X: x, Y: y, Width: width, Height: height, Confidence: 1}
}

func visualRelayoutCandidates(solved officeNormalizedRect, aspect, slideWidth, slideHeight float64) []officeVisualRelayoutCandidate {
	return []officeVisualRelayoutCandidate{
		{Name: "focused_crop", Bounds: solved, Aspect: aspect},
		{Name: "full_width_evidence", Bounds: visualRelayoutBounds(0.06, 0.14, 0.88, aspect, slideWidth, slideHeight), Aspect: aspect},
		{Name: "dedicated_appendix_area", Bounds: visualRelayoutBounds(0.12, 0.16, 0.76, aspect, slideWidth, slideHeight), Aspect: aspect},
	}
}

func visualRelayoutCandidatesForAsset(projectDir string, asset officeVisualAsset, background string, solved officeNormalizedRect, aspect, slideWidth, slideHeight float64) []officeVisualRelayoutCandidate {
	basePath, baseVariantID, _, baseWidth, baseHeight := resolveVisualAssetForBackground(projectDir, asset, background)
	baseAspect := visualAssetAspect(asset, baseWidth, baseHeight)
	if baseAspect <= 0 {
		baseAspect = aspect
	}
	candidates := visualRelayoutCandidates(solved, baseAspect, slideWidth, slideHeight)
	for index := range candidates {
		candidates[index].AssetPath = basePath
		candidates[index].VariantID = baseVariantID
	}
	targetAspect := aspect
	bestDistance := math.MaxFloat64
	for _, variant := range asset.Variants {
		if variant.Purpose != "layout_crop" || variant.PixelWidth <= 0 || variant.PixelHeight <= 0 {
			continue
		}
		variantAspect := float64(variant.PixelWidth) / float64(variant.PixelHeight)
		distance := math.Abs(variantAspect - targetAspect)
		if distance >= bestDistance {
			continue
		}
		bestDistance = distance
		candidates[0].AssetPath = resolveProjectPath(projectDir, variant.Path)
		candidates[0].VariantID = variant.VariantID
		candidates[0].Aspect = variantAspect
		candidates[0].Bounds = visualRelayoutBounds(solved.X, solved.Y, solved.Width, variantAspect, slideWidth, slideHeight)
	}
	return candidates
}

type officePaidGradeSlideMetrics struct {
	OccupiedAreaRatio       float64
	OccupiedWidthRatio      float64
	OccupiedHeightRatio     float64
	MainVisualAreaRatio     float64
	EmptyContainerAreaRatio float64
	TitleTextSize           float64
	CardCount               int
	SemanticVisuals         int
	DefaultChartCount       int
	EnglishTagCount         int
	Signature               string
}

// inspectPaidGradePresentationComposition turns the paid-grade visual promise
// into editable-shape evidence. It intentionally evaluates composition signals
// instead of prescribing a fixed slide template.
func inspectPaidGradePresentationComposition(project officeProject, projectDir, officecli string) []officeProjectIssue {
	if project.QualityPolicy == nil || !project.QualityPolicy.RequirePaidGradeVisuals || project.ContentVisualPlan == nil || officecli == "" {
		return nil
	}
	deliverables := map[string]officeProjectDeliverable{}
	for _, item := range project.Deliverables {
		deliverables[item.DeliverableID] = item
	}
	issues := []officeProjectIssue{}
	storyboardConstraints := agentStoryboardConstraints(project.AgentProduction)
	for _, layout := range project.ContentVisualPlan.Layouts {
		if !strings.EqualFold(layout.Format, "pptx") {
			continue
		}
		item, ok := deliverables[layout.DeliverableID]
		if !ok {
			continue
		}
		path := resolveProjectPath(projectDir, item.Path)
		signatures := map[string][]int{}
		for _, claim := range layout.Slides {
			if strings.EqualFold(claim.Role, "cover") {
				continue
			}
			node, err := officeCLIGetNode(officecli, path, fmt.Sprintf("/slide[%d]", claim.SlideNumber), 2)
			if err != nil {
				issues = append(issues, officeProjectIssue{Code: "quality.visual_paid_grade_readback", DeliverableID: layout.DeliverableID, Message: fmt.Sprintf("slide %d composition could not be read back: %v", claim.SlideNumber, err)})
				continue
			}
			metrics := measurePaidGradeSlide(node, 960, 540)
			signatures[metrics.Signature] = append(signatures[metrics.Signature], claim.SlideNumber)
			formMatched, _ := presentationVisualFormMatches(node, claim.VisualForm)
			substantiveForm := formMatched && map[string]bool{
				"kpi": true, "trend": true, "risk_matrix": true, "responsibility_matrix": true,
				"decision_contract": true, "diagram": true, "comparison": true,
				"timeline": true, "composition": true,
			}[strings.ToLower(strings.TrimSpace(claim.VisualForm))]
			if !claim.AllowSparse && (metrics.OccupiedAreaRatio < 0.28 || metrics.OccupiedHeightRatio < 0.55) {
				issues = append(issues, officeProjectIssue{Code: "quality.visual_invalid_whitespace", DeliverableID: layout.DeliverableID, Message: fmt.Sprintf("slide %d uses only %.0f%% of page area and %.0f%% of page height", claim.SlideNumber, metrics.OccupiedAreaRatio*100, metrics.OccupiedHeightRatio*100)})
			}
			if !claim.AllowSparse && metrics.OccupiedWidthRatio < 0.78 {
				issues = append(issues, officeProjectIssue{Code: "quality.visual_invalid_horizontal_span", DeliverableID: layout.DeliverableID, Message: fmt.Sprintf("slide %d uses only %.0f%% of page width; the composition appears authored for a narrower canvas", claim.SlideNumber, metrics.OccupiedWidthRatio*100)})
			}
			if metrics.TitleTextSize < 30 {
				issues = append(issues, officeProjectIssue{Code: "quality.visual_title_hierarchy", DeliverableID: layout.DeliverableID, Message: fmt.Sprintf("slide %d has no prominent top-level title of at least 30pt", claim.SlideNumber)})
			}
			if !substantiveForm && metrics.SemanticVisuals == 0 && metrics.CardCount >= 4 && !strings.EqualFold(claim.VisualForm, "kpi") {
				issues = append(issues, officeProjectIssue{Code: "quality.visual_card_dominance", DeliverableID: layout.DeliverableID, Message: fmt.Sprintf("slide %d is implemented as %d repeated cards without a content-specific chart, table, image or connected diagram", claim.SlideNumber, metrics.CardCount)})
			}
			if metrics.DefaultChartCount > 0 {
				issues = append(issues, officeProjectIssue{Code: "quality.visual_default_chart_style", DeliverableID: layout.DeliverableID, Message: fmt.Sprintf("slide %d still uses %d chart(s) with default Office gridlines or palette", claim.SlideNumber, metrics.DefaultChartCount)})
			}
			if strings.HasPrefix(strings.ToLower(project.Locale), "zh") && metrics.EnglishTagCount > 0 {
				issues = append(issues, officeProjectIssue{Code: "quality.visual_meaningless_english_label", DeliverableID: layout.DeliverableID, Message: fmt.Sprintf("slide %d contains %d decorative English management label(s) in a Chinese decision document", claim.SlideNumber, metrics.EnglishTagCount)})
			}
			for _, violation := range storyboardExcludedContentViolations(metrics, storyboardConstraints[claim.SlideNumber]) {
				issues = append(issues, officeProjectIssue{Code: "quality.storyboard_excluded_content_present", DeliverableID: layout.DeliverableID, Message: fmt.Sprintf("slide %d violates storyboard excludedContent: %s", claim.SlideNumber, violation)})
			}
			if len(claim.FactRefs) == 0 && !strings.EqualFold(claim.Role, "action") {
				issues = append(issues, officeProjectIssue{Code: "quality.visual_evidence_density", DeliverableID: layout.DeliverableID, Message: fmt.Sprintf("slide %d has no source-backed fact evidence", claim.SlideNumber)})
			}
			requiresSizedFocalObject := strings.EqualFold(strings.TrimSpace(claim.VisualForm), "diagram") || !substantiveForm
			if requiresSizedFocalObject && presentationVisualFormRequiresGeometryReadback(claim.VisualForm) && metrics.MainVisualAreaRatio < 0.10 {
				issues = append(issues, officeProjectIssue{Code: "quality.visual_main_focus_too_small", DeliverableID: layout.DeliverableID, Message: fmt.Sprintf("slide %d main visual occupies only %.0f%% of the page", claim.SlideNumber, metrics.MainVisualAreaRatio*100)})
			}
			if metrics.EmptyContainerAreaRatio >= 0.30 && metrics.MainVisualAreaRatio < 0.12 {
				issues = append(issues, officeProjectIssue{Code: "quality.visual_empty_container_dominance", DeliverableID: layout.DeliverableID, Message: fmt.Sprintf("slide %d has an empty container occupying %.0f%% of the page while the main visual occupies only %.0f%%", claim.SlideNumber, metrics.EmptyContainerAreaRatio*100, metrics.MainVisualAreaRatio*100)})
			}
		}
		for signature, slideNumbers := range signatures {
			if len(slideNumbers) >= 3 {
				issues = append(issues, officeProjectIssue{Code: "quality.visual_repetitive_composition", DeliverableID: layout.DeliverableID, Message: fmt.Sprintf("slides %v repeat the same composition signature %s instead of adapting the form to the content", slideNumbers, signature)})
			}
		}
	}
	return issues
}

func measurePaidGradeSlide(root officeCLINode, pageWidth, pageHeight float64) officePaidGradeSlideMetrics {
	nodes := flattenOfficeNodes(root)
	minX, minY, maxX, maxY := pageWidth, pageHeight, 0.0, 0.0
	occupiedArea, mainVisualArea, emptyContainerArea, titleTextSize, cards, semantic, defaultCharts, englishTags := 0.0, 0.0, 0.0, 0.0, 0, 0, 0, 0
	typeCounts := map[string]int{}
	for _, node := range nodes {
		rect, ok := officeNodeRect(node)
		if !ok || rect.X < -1 || rect.Y < -1 {
			continue
		}
		area := math.Min(rect.Width, pageWidth) * math.Min(rect.Height, pageHeight)
		if area <= 0 || area >= pageWidth*pageHeight*0.90 {
			continue
		}
		minX, minY = math.Min(minX, rect.X), math.Min(minY, rect.Y)
		maxX, maxY = math.Max(maxX, math.Min(pageWidth, rect.X+rect.Width)), math.Max(maxY, math.Min(pageHeight, rect.Y+rect.Height))
		occupiedArea += area
		typeName := strings.ToLower(strings.TrimSpace(node.Type))
		geometry := strings.ToLower(strings.TrimSpace(fmt.Sprint(node.Format["geometry"])))
		typeCounts[typeName]++
		isSemantic := typeName == "chart" || typeName == "table" || typeName == "picture" || typeName == "group" || typeName == "connector" || strings.Contains(geometry, "arrow") || strings.Contains(geometry, "chevron")
		if isSemantic {
			semantic++
			mainVisualArea += area
		}
		if typeName == "chart" && chartUsesDefaultOfficeStyle(node) {
			defaultCharts++
		}
		if (typeName == "shape" || typeName == "textbox") && hasMeaninglessEnglishManagementTag(node.Text) {
			englishTags++
		}
		fill := strings.ToLower(strings.TrimSpace(fmt.Sprint(node.Format["fill"])))
		if typeName == "shape" && strings.TrimSpace(node.Text) == "" && fill != "" && fill != "none" && (strings.Contains(geometry, "round") || strings.Contains(geometry, "rect")) {
			emptyContainerArea = math.Max(emptyContainerArea, area)
		}
		if rect.Y < pageHeight*0.24 && strings.TrimSpace(node.Text) != "" {
			if size, ok := officeLengthPoints(node.Format["size"]); ok {
				titleTextSize = math.Max(titleTextSize, size)
			}
		}
		if typeName == "shape" && fill != "" && fill != "none" && strings.TrimSpace(node.Text) != "" && (strings.Contains(geometry, "round") || strings.Contains(geometry, "rect")) {
			cards++
		}
	}
	pageArea := pageWidth * pageHeight
	bboxArea := math.Max(0, maxX-minX) * math.Max(0, maxY-minY)
	occupiedWidthRatio := math.Max(0, maxX-minX) / pageWidth
	occupiedHeightRatio := math.Max(0, maxY-minY) / pageHeight
	signature := fmt.Sprintf("chart:%d|table:%d|picture:%d|group:%d|connector:%d|cards:%d|span:%d:%d", typeCounts["chart"], typeCounts["table"], typeCounts["picture"], typeCounts["group"], typeCounts["connector"], cards, int(math.Round(occupiedWidthRatio*4)), int(math.Round(occupiedHeightRatio*4)))
	return officePaidGradeSlideMetrics{
		OccupiedAreaRatio:       math.Min(1, math.Max(occupiedArea, bboxArea)/pageArea),
		OccupiedWidthRatio:      occupiedWidthRatio,
		OccupiedHeightRatio:     occupiedHeightRatio,
		MainVisualAreaRatio:     math.Min(1, mainVisualArea/pageArea),
		EmptyContainerAreaRatio: math.Min(1, emptyContainerArea/pageArea),
		TitleTextSize:           titleTextSize, CardCount: cards, SemanticVisuals: semantic,
		DefaultChartCount: defaultCharts, EnglishTagCount: englishTags, Signature: signature,
	}
}

func chartUsesDefaultOfficeStyle(node officeCLINode) bool {
	gridlines := strings.ToLower(strings.TrimSpace(fmt.Sprint(node.Format["gridlines"])))
	if gridlines == "true" || gridlines == "1" || gridlines == "on" {
		return true
	}
	defaultColors := map[string]bool{
		"#4472c4": true, "#ed7d31": true, "#a5a5a5": true, "#ffc000": true,
		"#5b9bd5": true, "#70ad47": true,
	}
	matched := 0
	for _, child := range node.Children {
		if strings.EqualFold(child.Type, "series") && defaultColors[strings.ToLower(strings.TrimSpace(fmt.Sprint(child.Format["color"])))] {
			matched++
		}
	}
	return matched >= 2
}

func hasMeaninglessEnglishManagementTag(text string) bool {
	normalized := strings.ToUpper(strings.Join(strings.Fields(text), " "))
	for _, label := range []string{"COST OF WAITING", "PRIORITY", "SUCCESS CRITERIA", "NEXT ACTION", "DECISION REQUEST", "MANAGEMENT SUMMARY"} {
		if normalized == label || strings.HasPrefix(normalized, label+" ") || strings.HasPrefix(normalized, label+"\n") {
			return true
		}
	}
	return false
}

func agentStoryboardConstraints(production *officeAgentProduction) map[int][]string {
	result := map[int][]string{}
	if production == nil {
		return result
	}
	for _, stage := range production.Stages {
		if stage.StageID != "storyboard" {
			continue
		}
		var artifact struct {
			Pages []struct {
				Order           int      `json:"order"`
				ExcludedContent []string `json:"excludedContent"`
			} `json:"pages"`
		}
		if json.Unmarshal(stage.Result, &artifact) != nil {
			return result
		}
		for _, page := range artifact.Pages {
			result[page.Order] = append([]string{}, page.ExcludedContent...)
		}
	}
	return result
}

func storyboardExcludedContentViolations(metrics officePaidGradeSlideMetrics, excluded []string) []string {
	violations := []string{}
	for _, constraint := range excluded {
		normalized := strings.ToLower(strings.TrimSpace(constraint))
		switch {
		case strings.Contains(normalized, "卡片墙") && metrics.CardCount >= 3:
			violations = append(violations, constraint)
		case (strings.Contains(normalized, "默认图表") || strings.Contains(normalized, "默认网格") || strings.Contains(normalized, "默认图例")) && metrics.DefaultChartCount > 0:
			violations = append(violations, constraint)
		case (strings.Contains(normalized, "英文标签") || strings.Contains(normalized, "english label")) && metrics.EnglishTagCount > 0:
			violations = append(violations, constraint)
		}
	}
	return violations
}

func inspectPresentationVisualForms(project officeProject, projectDir, officecli string) []officeProjectIssue {
	if project.ContentVisualPlan == nil || officecli == "" {
		return nil
	}
	deliverables := map[string]officeProjectDeliverable{}
	for _, deliverable := range project.Deliverables {
		deliverables[deliverable.DeliverableID] = deliverable
	}
	issues := []officeProjectIssue{}
	for _, layout := range project.ContentVisualPlan.Layouts {
		if !strings.EqualFold(layout.Format, "pptx") {
			continue
		}
		deliverable, found := deliverables[layout.DeliverableID]
		if !found {
			continue
		}
		path := resolveProjectPath(projectDir, deliverable.Path)
		for _, claim := range layout.Slides {
			if !presentationVisualFormRequiresGeometryReadback(claim.VisualForm) {
				continue
			}
			slide, err := officeCLIGetNode(officecli, path, fmt.Sprintf("/slide[%d]", claim.SlideNumber), 2)
			if err != nil {
				issues = append(issues, officeProjectIssue{
					Code: "quality.presentation_visual_form_readback", DeliverableID: layout.DeliverableID,
					Message: fmt.Sprintf("slide %d visual form could not be read back: %v", claim.SlideNumber, err),
				})
				continue
			}
			matched, reason := presentationVisualFormMatches(slide, claim.VisualForm)
			if !matched {
				issues = append(issues, officeProjectIssue{
					Code: "quality.presentation_visual_form_mismatch", DeliverableID: layout.DeliverableID,
					Message: fmt.Sprintf("slide %d declares %s but its editable Shape/Connector geometry does not implement it: %s", claim.SlideNumber, claim.VisualForm, reason),
				})
			}
		}
	}
	return issues
}

func presentationVisualFormRequiresGeometryReadback(form string) bool {
	switch strings.ToLower(strings.TrimSpace(form)) {
	case "kpi", "trend", "risk_matrix", "responsibility_matrix", "decision_contract", "diagram", "comparison", "timeline", "composition":
		return true
	default:
		return false
	}
}

func presentationVisualFormMatches(slide officeCLINode, form string) (bool, string) {
	nodes := flattenOfficeNodes(slide)
	switch strings.ToLower(strings.TrimSpace(form)) {
	case "kpi":
		largeValues := 0
		for _, node := range nodes {
			size, ok := officeLengthPoints(node.Format["size"])
			if ok && size >= 20 && strings.TrimSpace(node.Text) != "" {
				largeValues++
			}
		}
		if largeValues >= 2 {
			return true, ""
		}
		return false, fmt.Sprintf("found %d prominent KPI values; need at least 2", largeValues)
	case "trend":
		charts, series := 0, 0
		for _, node := range nodes {
			switch strings.ToLower(node.Type) {
			case "chart":
				charts++
			case "series":
				series++
			}
		}
		if charts >= 1 && series >= 2 {
			return true, ""
		}
		return false, fmt.Sprintf("found %d editable charts and %d series; need one chart with at least two series", charts, series)
	case "risk_matrix":
		quadrants := []officeRect{}
		for _, node := range nodes {
			fill := strings.TrimSpace(strings.ToLower(fmt.Sprint(node.Format["fill"])))
			if fill == "" || fill == "none" || strings.TrimSpace(node.Text) == "" {
				continue
			}
			rect, ok := officeNodeRect(node)
			if ok {
				quadrants = append(quadrants, rect)
			}
		}
		if hasTwoByTwoVisualMatrix(quadrants) {
			return true, ""
		}
		return false, fmt.Sprintf("found %d filled regions but not a complete 2x2 matrix", len(quadrants))
	case "responsibility_matrix":
		cells := []officeRect{}
		for _, node := range nodes {
			fill := strings.TrimSpace(strings.ToLower(fmt.Sprint(node.Format["fill"])))
			if fill == "" || fill == "none" || strings.TrimSpace(node.Text) == "" {
				continue
			}
			if rect, ok := officeNodeRect(node); ok {
				cells = append(cells, rect)
			}
		}
		if hasVisualGrid(cells, 4, 2) {
			return true, ""
		}
		return false, fmt.Sprintf("found %d filled cells but not a complete four-column responsibility matrix", len(cells))
	case "decision_contract":
		arrows := 0
		for _, node := range nodes {
			geometry := strings.ToLower(strings.TrimSpace(fmt.Sprint(node.Format["geometry"])))
			if strings.Contains(geometry, "arrow") || strings.Contains(geometry, "chevron") {
				arrows++
			}
		}
		if arrows >= 3 {
			return true, ""
		}
		return false, fmt.Sprintf("found %d directional decision stages; need at least 3", arrows)
	case "diagram":
		groups, connectors := 0, 0
		for _, node := range nodes {
			switch strings.ToLower(node.Type) {
			case "group":
				groups++
			case "connector":
				connectors++
			}
		}
		if groups >= 1 && connectors >= 2 {
			return true, ""
		}
		return false, fmt.Sprintf("found %d editable groups and %d attached connectors", groups, connectors)
	case "comparison":
		regions := []officeRect{}
		fills := map[string]bool{}
		for _, node := range nodes {
			fill := strings.ToLower(strings.TrimSpace(fmt.Sprint(node.Format["fill"])))
			if fill == "" || fill == "none" || strings.TrimSpace(node.Text) == "" {
				continue
			}
			if rect, ok := officeNodeRect(node); ok {
				regions = append(regions, rect)
				fills[fill] = true
			}
		}
		if len(fills) >= 2 && (hasVisualGrid(regions, 3, 1) || hasAsymmetricComparison(regions)) {
			return true, ""
		}
		return false, fmt.Sprintf("found %d filled option regions and %d distinct treatments; need either three comparable columns or one dominant recommendation beside two stacked alternatives", len(regions), len(fills))
	case "timeline":
		milestones, connectors := 0, 0
		for _, node := range nodes {
			geometry := strings.ToLower(strings.TrimSpace(fmt.Sprint(node.Format["geometry"])))
			if strings.EqualFold(node.Type, "connector") {
				connectors++
			}
			if strings.EqualFold(node.Type, "shape") && (strings.Contains(geometry, "ellipse") || strings.Contains(geometry, "circle")) && strings.TrimSpace(node.Text) != "" {
				milestones++
			}
		}
		if milestones >= 3 && connectors >= 2 {
			return true, ""
		}
		return false, fmt.Sprintf("found %d milestone nodes and %d connectors; need at least three milestones joined by two directional connectors", milestones, connectors)
	case "composition":
		dominantPanel, leftText, rightText := false, false, false
		for _, node := range nodes {
			rect, ok := officeNodeRect(node)
			if !ok || strings.TrimSpace(node.Text) == "" {
				continue
			}
			fill := strings.ToLower(strings.TrimSpace(fmt.Sprint(node.Format["fill"])))
			if fill != "" && fill != "none" && rect.Width*rect.Height >= 960*540*0.12 {
				dominantPanel = true
			}
			if rect.X+rect.Width/2 < 480 {
				leftText = true
			} else {
				rightText = true
			}
		}
		if dominantPanel && leftText && rightText {
			return true, ""
		}
		return false, "editorial split needs one substantive focal panel and supporting evidence on the opposite side"
	default:
		return true, ""
	}
}

func hasVisualGrid(rects []officeRect, minimumColumns, minimumRows int) bool {
	if len(rects) < minimumColumns*minimumRows {
		return false
	}
	xCenters, yCenters := []float64{}, []float64{}
	for _, rect := range rects {
		xCenters = append(xCenters, rect.X+rect.Width/2)
		yCenters = append(yCenters, rect.Y+rect.Height/2)
	}
	clusterCount := func(values []float64, tolerance float64) int {
		sort.Float64s(values)
		clusters := 0
		last := 0.0
		for _, value := range values {
			if clusters == 0 || math.Abs(value-last) > tolerance {
				clusters++
				last = value
			}
		}
		return clusters
	}
	return clusterCount(xCenters, 18) >= minimumColumns && clusterCount(yCenters, 18) >= minimumRows
}

func hasAsymmetricComparison(rects []officeRect) bool {
	if len(rects) < 3 {
		return false
	}
	for dominantIndex, dominant := range rects {
		if dominant.Width*dominant.Height <= 0 {
			continue
		}
		alternatives := []officeRect{}
		for index, candidate := range rects {
			if index == dominantIndex {
				continue
			}
			horizontallySeparated := candidate.X >= dominant.X+dominant.Width-8 || dominant.X >= candidate.X+candidate.Width-8
			if horizontallySeparated && dominant.Width >= candidate.Width*1.45 && dominant.Height >= candidate.Height*1.75 {
				alternatives = append(alternatives, candidate)
			}
		}
		if len(alternatives) < 2 {
			continue
		}
		for first := 0; first < len(alternatives); first++ {
			for second := first + 1; second < len(alternatives); second++ {
				a, b := alternatives[first], alternatives[second]
				verticalSeparation := math.Abs((a.Y+a.Height/2)-(b.Y+b.Height/2)) > math.Min(a.Height, b.Height)*0.65
				xAlignment := math.Abs((a.X+a.Width/2)-(b.X+b.Width/2)) <= math.Max(a.Width, b.Width)*0.25
				if verticalSeparation && xAlignment {
					return true
				}
			}
		}
	}
	return false
}

func flattenOfficeNodes(root officeCLINode) []officeCLINode {
	nodes := []officeCLINode{}
	var visit func(officeCLINode)
	visit = func(node officeCLINode) {
		nodes = append(nodes, node)
		for _, child := range node.Children {
			visit(child)
		}
	}
	visit(root)
	return nodes
}

func officeNodeRect(node officeCLINode) (officeRect, bool) {
	x, okX := officeLengthPoints(node.Format["x"])
	y, okY := officeLengthPoints(node.Format["y"])
	width, okW := officeLengthPoints(node.Format["width"])
	height, okH := officeLengthPoints(node.Format["height"])
	return officeRect{X: x, Y: y, Width: width, Height: height}, okX && okY && okW && okH && width > 0 && height > 0
}

func hasTwoByTwoVisualMatrix(rects []officeRect) bool {
	if len(rects) < 4 {
		return false
	}
	minX, maxX := math.Inf(1), math.Inf(-1)
	minY, maxY := math.Inf(1), math.Inf(-1)
	centers := make([][2]float64, 0, len(rects))
	for _, rect := range rects {
		x, y := rect.X+rect.Width/2, rect.Y+rect.Height/2
		centers = append(centers, [2]float64{x, y})
		minX, maxX = min(minX, x), max(maxX, x)
		minY, maxY = min(minY, y), max(maxY, y)
	}
	if maxX-minX < 40 || maxY-minY < 40 {
		return false
	}
	midX, midY := (minX+maxX)/2, (minY+maxY)/2
	occupied := [4]bool{}
	for _, center := range centers {
		index := 0
		if center[0] >= midX {
			index++
		}
		if center[1] >= midY {
			index += 2
		}
		occupied[index] = true
	}
	return occupied[0] && occupied[1] && occupied[2] && occupied[3]
}

func applyProjectAdaptiveComposition(project officeProject, deliverableID, targetPath, projectDir, officecli string) ([]officeVisualPlacement, error) {
	if project.Goal.AdaptiveCompositionVersion == nil || *project.Goal.AdaptiveCompositionVersion != 1 ||
		project.Goal.VisualAssetEngineVersion == nil || *project.Goal.VisualAssetEngineVersion != 1 ||
		project.ContentVisualPlan == nil || len(project.VisualAssets) == 0 {
		return nil, nil
	}
	layout, found := projectVisualLayout(project, deliverableID)
	if !found {
		return nil, nil
	}
	assets := map[string]officeVisualAsset{}
	for _, asset := range project.VisualAssets {
		assets[asset.AssetID] = asset
	}
	planned := plannedVisualsForLayout(layout)
	if len(planned) == 0 {
		return nil, nil
	}
	switch strings.ToLower(layout.Format) {
	case "pptx":
		return composePresentationVisuals(targetPath, projectDir, officecli, layout, planned, assets)
	case "docx":
		return composeWordVisuals(targetPath, projectDir, officecli, project, layout, planned, assets)
	case "xlsx":
		return composeWorkbookVisuals(targetPath, projectDir, officecli, layout, planned, assets)
	default:
		return nil, fmt.Errorf("adaptive composition does not support editable format %s", layout.Format)
	}
}

func projectVisualLayout(project officeProject, deliverableID string) (officeDeliverableLayout, bool) {
	if project.ContentVisualPlan == nil {
		return officeDeliverableLayout{}, false
	}
	for _, layout := range project.ContentVisualPlan.Layouts {
		if layout.DeliverableID == deliverableID {
			return layout, true
		}
	}
	return officeDeliverableLayout{}, false
}

func plannedVisualsForLayout(layout officeDeliverableLayout) []officePlannedVisual {
	items := []officePlannedVisual{}
	seen := map[string]bool{}
	if strings.EqualFold(layout.Format, "pptx") {
		for _, slide := range layout.Slides {
			for _, assetID := range slide.AssetRefs {
				key := fmt.Sprintf("%d|%s", slide.SlideNumber, assetID)
				if seen[key] {
					continue
				}
				seen[key] = true
				items = append(items, officePlannedVisual{
					AssetID: assetID, PlacementID: stableVisualPlacementID(layout.DeliverableID, key),
					Target: fmt.Sprintf("/slide[%d]", slide.SlideNumber), ContentRole: slide.Role,
					AssetPurpose: slide.VisualForm, SlideNumber: slide.SlideNumber,
				})
			}
		}
	}
	for _, block := range layout.Blocks {
		for _, assetID := range block.AssetRefs {
			key := block.BlockID + "|" + assetID
			if strings.EqualFold(layout.Format, "pptx") {
				// PPT page placement must be explicit in slides so the local executor
				// never guesses which page should carry a business image.
				if slicesContainsPlannedAsset(items, assetID) {
					continue
				}
				continue
			}
			if seen[key] {
				continue
			}
			seen[key] = true
			items = append(items, officePlannedVisual{
				AssetID: assetID, PlacementID: stableVisualPlacementID(layout.DeliverableID, key),
				Target: block.BlockID, ContentRole: block.LayoutRole, AssetPurpose: block.AssetPurpose,
				SectionRef: block.SectionRef,
			})
		}
	}
	return items
}

func slicesContainsPlannedAsset(items []officePlannedVisual, assetID string) bool {
	for _, item := range items {
		if item.AssetID == assetID {
			return true
		}
	}
	return false
}

func stableVisualPlacementID(deliverableID, identity string) string {
	digest := sha256.Sum256([]byte(deliverableID + "\x00" + identity))
	return "visual-" + hex.EncodeToString(digest[:8])
}

func visualMarker(assetID, placementID, variantID string) string {
	marker := officeVisualMarkerPrefix + "asset=" + assetID + ";placement=" + placementID
	if variantID != "" {
		marker += ";variant=" + variantID
	}
	return marker
}

func resolveVisualAssetForBackground(projectDir string, asset officeVisualAsset, background string) (string, string, string, int, int) {
	preferred := asset.PreferredOnLight
	if background == "dark" {
		preferred = asset.PreferredOnDark
	}
	for _, variant := range asset.Variants {
		if variant.VariantID == preferred {
			return resolveProjectPath(projectDir, variant.Path), variant.VariantID, variant.SHA256, variant.PixelWidth, variant.PixelHeight
		}
	}
	if asset.NormalizedPath != "" {
		width, height := 0, 0
		if asset.NormalizedPixelWidth != nil {
			width = *asset.NormalizedPixelWidth
		}
		if asset.NormalizedPixelHeight != nil {
			height = *asset.NormalizedPixelHeight
		}
		return resolveProjectPath(projectDir, asset.NormalizedPath), "", asset.NormalizedSHA256, width, height
	}
	width, height := 0, 0
	if asset.PixelWidth != nil {
		width = *asset.PixelWidth
	}
	if asset.PixelHeight != nil {
		height = *asset.PixelHeight
	}
	return resolveProjectPath(projectDir, asset.Path), "", asset.SHA256, width, height
}

func composePresentationVisuals(targetPath, projectDir, officecli string, layout officeDeliverableLayout, planned []officePlannedVisual, assets map[string]officeVisualAsset) ([]officeVisualPlacement, error) {
	root, err := officeCLIGetNode(officecli, targetPath, "/", 0)
	if err != nil {
		return nil, err
	}
	slideWidth, okW := officeLengthPoints(root.Format["slideWidth"])
	slideHeight, okH := officeLengthPoints(root.Format["slideHeight"])
	if !okW || !okH || slideWidth <= 0 || slideHeight <= 0 {
		return nil, errors.New("PowerPoint slide dimensions are unavailable for adaptive composition")
	}
	placements := []officeVisualPlacement{}
	occupiedBySlide := map[int][]officeRect{}
	for _, item := range planned {
		asset, found := assets[item.AssetID]
		if !found {
			return nil, fmt.Errorf("adaptive composition references unavailable visual asset %s", item.AssetID)
		}
		occupied, loaded := occupiedBySlide[item.SlideNumber]
		if !loaded {
			slide, queryErr := officeCLIGetNode(officecli, targetPath, item.Target, 1)
			if queryErr != nil {
				return nil, queryErr
			}
			occupied = officeNodeOccupiedRects(slide, slideWidth, slideHeight)
		}
		slide, queryErr := officeCLIGetNode(officecli, targetPath, item.Target, 1)
		if queryErr != nil {
			return nil, queryErr
		}
		background := officeVisualBackgroundKind(slide)
		assetPath, variantID, sourceHash, pixelWidth, pixelHeight := resolveVisualAssetForBackground(projectDir, asset, background)
		aspect := visualAssetAspect(asset, pixelWidth, pixelHeight)
		bounds, solveErr := solveSlideVisualBounds(slideWidth, slideHeight, aspect, asset.Role, layout.Density, layout.LayoutIntent.ReadingFlow, occupied)
		if solveErr != nil {
			return nil, fmt.Errorf("compose %s on %s: %w", item.AssetID, item.Target, solveErr)
		}
		marker := visualMarker(item.AssetID, item.PlacementID, variantID)
		args := []string{"add", targetPath, item.Target, "--type", "picture",
			"--prop", "src=" + assetPath,
			"--prop", fmt.Sprintf("x=%.3fpt", bounds.X*slideWidth),
			"--prop", fmt.Sprintf("y=%.3fpt", bounds.Y*slideHeight),
			"--prop", fmt.Sprintf("width=%.3fpt", bounds.Width*slideWidth),
			"--prop", fmt.Sprintf("height=%.3fpt", bounds.Height*slideHeight),
			"--prop", "name=" + marker, "--prop", "alt=" + marker, "--json"}
		if output, callErr := commandCombinedOutput(officecli, args...); callErr != nil {
			return nil, fmt.Errorf("insert adaptive PowerPoint visual %s: %s", item.AssetID, strings.TrimSpace(output))
		}
		occupied = append(occupied, officeRect{X: bounds.X * slideWidth, Y: bounds.Y * slideHeight, Width: bounds.Width * slideWidth, Height: bounds.Height * slideHeight})
		occupiedBySlide[item.SlideNumber] = occupied
		placements = append(placements, officeVisualPlacement{
			PlacementID: item.PlacementID, DeliverableID: layout.DeliverableID, AssetID: item.AssetID,
			Format: "pptx", Target: item.Target, ContentRole: item.ContentRole, AssetPurpose: item.AssetPurpose,
			VariantID: variantID, SourceSHA256: sourceHash,
			Bounds: bounds, Solver: "largest-free-region-v1", Source: "contentVisualPlan",
		})
	}
	return placements, nil
}

func composeWordVisuals(targetPath, projectDir, officecli string, project officeProject, layout officeDeliverableLayout, planned []officePlannedVisual, assets map[string]officeVisualAsset) ([]officeVisualPlacement, error) {
	paragraphs, err := officeCLIQueryNodes(officecli, targetPath, "paragraph")
	if err != nil {
		return nil, err
	}
	headlines := map[string]string{}
	for _, section := range project.ContentVisualPlan.Narrative {
		headlines[section.SectionID] = section.Headline
	}
	anchors := map[string]string{}
	placements := []officeVisualPlacement{}
	for _, item := range planned {
		asset, found := assets[item.AssetID]
		if !found {
			return nil, fmt.Errorf("adaptive composition references unavailable visual asset %s", item.AssetID)
		}
		anchor := anchors[item.SectionRef]
		if anchor == "" {
			// An explicit asset purpose can name a dedicated evidence appendix.
			// Prefer it over the narrative heading so a business image is not
			// inserted into a full executive-summary page by accident.
			anchor = findOfficeParagraphAnchor(paragraphs, item.AssetPurpose)
		}
		if anchor == "" {
			anchor = findOfficeParagraphAnchor(paragraphs, headlines[item.SectionRef])
		}
		assetPath, variantID, sourceHash, pixelWidth, pixelHeight := resolveVisualAssetForBackground(projectDir, asset, "light")
		width := wordVisualWidthInches(asset, layout.Density, pixelWidth, pixelHeight)
		marker := visualMarker(item.AssetID, item.PlacementID, variantID)
		args := []string{"add", targetPath, "/body", "--type", "picture"}
		if anchor != "" {
			args = append(args, "--after", anchor)
		}
		args = append(args,
			"--prop", "src="+assetPath,
			"--prop", fmt.Sprintf("width=%.3fin", width),
			"--prop", "name="+marker, "--prop", "alt="+marker, "--json")
		output, callErr := commandCombinedOutput(officecli, args...)
		if callErr != nil {
			return nil, fmt.Errorf("insert adaptive Word visual %s: %s", item.AssetID, strings.TrimSpace(output))
		}
		if inserted := officeCLIAddedPath(output); inserted != "" {
			anchors[item.SectionRef] = inserted
		}
		height := width / visualAssetAspect(asset, pixelWidth, pixelHeight)
		placements = append(placements, officeVisualPlacement{
			PlacementID: item.PlacementID, DeliverableID: layout.DeliverableID, AssetID: item.AssetID,
			Format: "docx", Target: map[bool]string{true: anchor, false: "/body"}[anchor != ""],
			ContentRole: item.ContentRole, AssetPurpose: item.AssetPurpose,
			VariantID: variantID, SourceSHA256: sourceHash,
			Bounds: officeNormalizedRect{X: 0.5, Y: 0, Width: width / 8.27, Height: height / 11.69, Confidence: 1},
			Solver: "section-flow-v1", Source: "contentVisualPlan",
		})
	}
	return placements, nil
}

func composeWorkbookVisuals(targetPath, projectDir, officecli string, layout officeDeliverableLayout, planned []officePlannedVisual, assets map[string]officeVisualAsset) ([]officeVisualPlacement, error) {
	sheetName, maxCol, maxRow, err := workbookPrimaryUsedRange(targetPath)
	if err != nil {
		return nil, err
	}
	placements := []officeVisualPlacement{}
	for index, item := range planned {
		asset, found := assets[item.AssetID]
		if !found {
			return nil, fmt.Errorf("adaptive composition references unavailable visual asset %s", item.AssetID)
		}
		assetPath, variantID, sourceHash, pixelWidth, pixelHeight := resolveVisualAssetForBackground(projectDir, asset, "light")
		fromCol, fromRow, toCol, toRow := solveWorkbookVisualAnchor(maxCol, maxRow, visualAssetAspect(asset, pixelWidth, pixelHeight), index)
		anchor := fmt.Sprintf("%s%d:%s%d", excelColumnName(fromCol), fromRow, excelColumnName(toCol), toRow)
		marker := visualMarker(item.AssetID, item.PlacementID, variantID)
		args := []string{"add", targetPath, "/" + sheetName, "--type", "picture",
			"--prop", "src=" + assetPath,
			"--prop", "anchor=" + anchor,
			"--prop", "name=" + marker, "--prop", "alt=" + marker, "--json"}
		if output, callErr := commandCombinedOutput(officecli, args...); callErr != nil {
			return nil, fmt.Errorf("insert adaptive Excel visual %s: %s", item.AssetID, strings.TrimSpace(output))
		}
		placements = append(placements, officeVisualPlacement{
			PlacementID: item.PlacementID, DeliverableID: layout.DeliverableID, AssetID: item.AssetID,
			Format: "xlsx", Target: "/" + sheetName, ContentRole: item.ContentRole, AssetPurpose: item.AssetPurpose,
			VariantID: variantID, SourceSHA256: sourceHash,
			Bounds: officeNormalizedRect{X: float64(fromCol - 1), Y: float64(fromRow - 1), Width: float64(toCol - fromCol + 1), Height: float64(toRow - fromRow + 1), Confidence: 1},
			Solver: "used-range-adjacent-v1", Source: "contentVisualPlan",
		})
	}
	return placements, nil
}

func visualAssetAspect(asset officeVisualAsset, width, height int) float64 {
	if width > 0 && height > 0 {
		return float64(width) / float64(height)
	}
	if asset.PixelWidth != nil && asset.PixelHeight != nil && *asset.PixelWidth > 0 && *asset.PixelHeight > 0 {
		return float64(*asset.PixelWidth) / float64(*asset.PixelHeight)
	}
	switch asset.Orientation {
	case "portrait":
		return 0.72
	case "landscape":
		return 1.5
	default:
		return 1
	}
}

func solveSlideVisualBounds(slideWidth, slideHeight, aspect float64, role, density, readingFlow string, occupied []officeRect) (officeNormalizedRect, error) {
	const columns, rows = 24, 14
	blocked := [rows][columns]bool{}
	marginX, marginY := slideWidth*0.045, slideHeight*0.055
	for row := 0; row < rows; row++ {
		for col := 0; col < columns; col++ {
			x := marginX + (float64(col)+0.5)*(slideWidth-2*marginX)/columns
			y := marginY + (float64(row)+0.5)*(slideHeight-2*marginY)/rows
			for _, rect := range occupied {
				padX, padY := slideWidth*0.012, slideHeight*0.018
				if x >= rect.X-padX && x <= rect.X+rect.Width+padX && y >= rect.Y-padY && y <= rect.Y+rect.Height+padY {
					blocked[row][col] = true
					break
				}
			}
		}
	}
	bestScore := -1.0
	best := officeRect{}
	contentWidth, contentHeight := slideWidth-2*marginX, slideHeight-2*marginY
	for top := 0; top < rows; top++ {
		for left := 0; left < columns; left++ {
			for bottom := top + 2; bottom <= rows; bottom++ {
				for right := left + 3; right <= columns; right++ {
					if gridRectBlocked(blocked, left, top, right, bottom) {
						continue
					}
					region := officeRect{
						X:      marginX + float64(left)*contentWidth/columns,
						Y:      marginY + float64(top)*contentHeight/rows,
						Width:  float64(right-left) * contentWidth / columns,
						Height: float64(bottom-top) * contentHeight / rows,
					}
					fit := fitRectAspect(region, aspect)
					area := fit.Width * fit.Height / (slideWidth * slideHeight)
					if area < 0.055 {
						continue
					}
					score := area
					flow := strings.ToLower(readingFlow)
					if strings.Contains(flow, "left") || strings.Contains(flow, "左") {
						score += (fit.X / slideWidth) * 0.035
					}
					if strings.Contains(flow, "right") || strings.Contains(flow, "右") {
						score += (1 - (fit.X+fit.Width)/slideWidth) * 0.035
					}
					if role == "logo" {
						score -= math.Abs(area-0.07) * 0.8
					}
					if density == "high" {
						score -= area * 0.06
					}
					if score > bestScore {
						bestScore, best = score, fit
					}
				}
			}
		}
	}
	if bestScore < 0 || best.Width <= 0 || best.Height <= 0 {
		return officeNormalizedRect{}, errors.New("no safe free region remains; split the page or reduce content instead of overlaying the image")
	}
	return officeNormalizedRect{
		X: best.X / slideWidth, Y: best.Y / slideHeight,
		Width: best.Width / slideWidth, Height: best.Height / slideHeight, Confidence: 1,
	}, nil
}

func gridRectBlocked(grid [14][24]bool, left, top, right, bottom int) bool {
	for row := top; row < bottom; row++ {
		for col := left; col < right; col++ {
			if grid[row][col] {
				return true
			}
		}
	}
	return false
}

func fitRectAspect(region officeRect, aspect float64) officeRect {
	if aspect <= 0 {
		aspect = 1
	}
	paddingX, paddingY := region.Width*0.035, region.Height*0.035
	region.X += paddingX
	region.Y += paddingY
	region.Width -= 2 * paddingX
	region.Height -= 2 * paddingY
	if region.Width/region.Height > aspect {
		width := region.Height * aspect
		region.X += (region.Width - width) / 2
		region.Width = width
	} else {
		height := region.Width / aspect
		region.Y += (region.Height - height) / 2
		region.Height = height
	}
	return region
}

func officeNodeOccupiedRects(node officeCLINode, slideWidth, slideHeight float64) []officeRect {
	items := []officeRect{}
	for _, child := range node.Children {
		x, okX := officeLengthPoints(child.Format["x"])
		y, okY := officeLengthPoints(child.Format["y"])
		width, okW := officeLengthPoints(child.Format["width"])
		height, okH := officeLengthPoints(child.Format["height"])
		if !okX || !okY || !okW || !okH || width <= 0 || height <= 0 {
			continue
		}
		if x >= slideWidth || y >= slideHeight || x+width <= 0 || y+height <= 0 {
			continue
		}
		items = append(items, officeRect{X: x, Y: y, Width: width, Height: height})
	}
	return items
}

func officeLengthPoints(value any) (float64, bool) {
	raw := strings.TrimSpace(fmt.Sprint(value))
	if raw == "" || raw == "<nil>" {
		return 0, false
	}
	lower := strings.ToLower(raw)
	factor := 1.0
	switch {
	case strings.HasSuffix(lower, "pt"):
		lower = strings.TrimSpace(strings.TrimSuffix(lower, "pt"))
	case strings.HasSuffix(lower, "in"):
		lower = strings.TrimSpace(strings.TrimSuffix(lower, "in"))
		factor = 72
	case strings.HasSuffix(lower, "cm"):
		lower = strings.TrimSpace(strings.TrimSuffix(lower, "cm"))
		factor = 72 / 2.54
	case strings.HasSuffix(lower, "mm"):
		lower = strings.TrimSpace(strings.TrimSuffix(lower, "mm"))
		factor = 72 / 25.4
	case strings.HasSuffix(lower, "emu"):
		lower = strings.TrimSpace(strings.TrimSuffix(lower, "emu"))
		factor = 1.0 / 12700
	case strings.HasSuffix(lower, "px"):
		lower = strings.TrimSpace(strings.TrimSuffix(lower, "px"))
		factor = 72.0 / 96.0
	}
	number, err := strconv.ParseFloat(lower, 64)
	return number * factor, err == nil
}

func officeCLIGetNode(officecli, file, path string, depth int) (officeCLINode, error) {
	output, err := commandCombinedOutput(officecli, "get", file, path, "--depth", strconv.Itoa(depth), "--json")
	if err != nil {
		return officeCLINode{}, fmt.Errorf("read Office layout %s: %s", path, strings.TrimSpace(output))
	}
	nodes, err := decodeOfficeCLINodes(output)
	if err != nil {
		return officeCLINode{}, err
	}
	if len(nodes) != 1 {
		return officeCLINode{}, fmt.Errorf("Office layout path %s returned %d nodes", path, len(nodes))
	}
	return nodes[0], nil
}

func officeCLIQueryNodes(officecli, file, selector string) ([]officeCLINode, error) {
	output, err := commandCombinedOutput(officecli, "query", file, selector, "--json")
	if err != nil {
		return nil, fmt.Errorf("query Office layout %s: %s", selector, strings.TrimSpace(output))
	}
	return decodeOfficeCLINodes(output)
}

func decodeOfficeCLINodes(output string) ([]officeCLINode, error) {
	var envelope officeCLIQueryEnvelope
	if err := json.Unmarshal([]byte(output), &envelope); err != nil {
		return nil, fmt.Errorf("invalid Office layout receipt: %w", err)
	}
	if !envelope.Success {
		return nil, errors.New("Office layout query failed")
	}
	return envelope.Data.Results, nil
}

func officeCLIAddedPath(output string) string {
	var envelope struct {
		Success bool `json:"success"`
		Data    any  `json:"data"`
	}
	if json.Unmarshal([]byte(output), &envelope) != nil || !envelope.Success {
		return ""
	}
	message := fmt.Sprint(envelope.Data)
	marker := " at "
	if index := strings.LastIndex(message, marker); index >= 0 {
		return strings.TrimSpace(message[index+len(marker):])
	}
	return ""
}

func findOfficeParagraphAnchor(nodes []officeCLINode, headline string) string {
	needle := normalizeSemanticText(headline)
	if needle == "" {
		return ""
	}
	for _, node := range nodes {
		text := normalizeSemanticText(node.Text)
		if text == needle || strings.Contains(text, needle) || strings.Contains(needle, text) {
			return node.Path
		}
	}
	return ""
}

func wordVisualWidthInches(asset officeVisualAsset, density string, pixelWidth, pixelHeight int) float64 {
	width := 5.8
	if asset.Role == "logo" || asset.Role == "icon" {
		width = 1.5
	} else if asset.Orientation == "portrait" {
		width = 3.6
	} else if asset.Orientation == "square" || (pixelWidth > 0 && pixelHeight > 0 && math.Abs(float64(pixelWidth)/float64(pixelHeight)-1) < 0.12) {
		width = 4.6
	}
	if density == "high" && width > 2 {
		width *= 0.88
	}
	return width
}

func officeVisualBackgroundKind(node officeCLINode) string {
	for key, value := range node.Format {
		lower := strings.ToLower(key + " " + fmt.Sprint(value))
		for _, token := range []string{"#000000", "#0b", "#111111", "#1a", "black", "dark", "深色", "黑"} {
			if strings.Contains(lower, token) {
				return "dark"
			}
		}
	}
	return "light"
}

func workbookPrimaryUsedRange(path string) (string, int, int, error) {
	archive, err := zip.OpenReader(path)
	if err != nil {
		return "", 0, 0, err
	}
	defer archive.Close()
	type sheet struct {
		Name string `xml:"name,attr"`
		RID  string `xml:"id,attr"`
	}
	var workbook struct {
		Sheets []sheet `xml:"sheets>sheet"`
	}
	if err := decodeZipXML(archive.File, "xl/workbook.xml", &workbook); err != nil {
		return "", 0, 0, err
	}
	if len(workbook.Sheets) == 0 {
		return "", 0, 0, errors.New("workbook has no worksheet")
	}
	type relationship struct {
		ID     string `xml:"Id,attr"`
		Target string `xml:"Target,attr"`
	}
	var rels struct {
		Relationships []relationship `xml:"Relationship"`
	}
	if err := decodeZipXML(archive.File, "xl/_rels/workbook.xml.rels", &rels); err != nil {
		return "", 0, 0, err
	}
	target := ""
	for _, rel := range rels.Relationships {
		if rel.ID == workbook.Sheets[0].RID {
			target = strings.TrimPrefix(strings.ReplaceAll(rel.Target, "\\", "/"), "/")
			break
		}
	}
	if target == "" {
		return "", 0, 0, errors.New("primary worksheet relationship is missing")
	}
	if !strings.HasPrefix(target, "xl/") {
		target = "xl/" + strings.TrimPrefix(target, "../")
	}
	var worksheet struct {
		Dimension struct {
			Ref string `xml:"ref,attr"`
		} `xml:"dimension"`
		Cells []struct {
			Ref string `xml:"r,attr"`
		} `xml:"sheetData>row>c"`
	}
	if err := decodeZipXML(archive.File, target, &worksheet); err != nil {
		return "", 0, 0, err
	}
	maxCol, maxRow := 1, 1
	for _, cell := range worksheet.Cells {
		col, row, ok := parseExcelCellRef(cell.Ref)
		if ok {
			maxCol = max(maxCol, col)
			maxRow = max(maxRow, row)
		}
	}
	return workbook.Sheets[0].Name, maxCol, maxRow, nil
}

func decodeZipXML(files []*zip.File, name string, target any) error {
	for _, entry := range files {
		if strings.EqualFold(strings.ReplaceAll(entry.Name, "\\", "/"), name) {
			stream, err := entry.Open()
			if err != nil {
				return err
			}
			defer stream.Close()
			return xml.NewDecoder(stream).Decode(target)
		}
	}
	return fmt.Errorf("Office package part is missing: %s", name)
}

func parseExcelCellRef(raw string) (int, int, bool) {
	match := officeCellRefPattern.FindStringSubmatch(strings.TrimSpace(raw))
	if match == nil {
		return 0, 0, false
	}
	col := 0
	for _, char := range strings.ToUpper(match[1]) {
		col = col*26 + int(char-'A'+1)
	}
	row, err := strconv.Atoi(match[2])
	return col, row, err == nil && row > 0
}

func solveWorkbookVisualAnchor(maxCol, maxRow int, aspect float64, index int) (int, int, int, int) {
	// A picture beside a modest data range silently creates a narrow second
	// print page in Excel/WPS. Keep it inside the existing column span and add
	// it as a full-width visual appendix below the used range instead. The row
	// count is derived from the image aspect using typical spreadsheet cell
	// proportions, then clamped to a readable page region.
	width := max(6, min(maxCol, 16))
	if aspect <= 0 {
		aspect = 1
	}
	height := int(math.Round(float64(width) * 3.2 / aspect))
	height = max(14, min(height, 32))
	fromCol := 1
	fromRow := maxRow + 2 + index*(height+2)
	return fromCol, fromRow, fromCol + width - 1, fromRow + height - 1
}

func excelColumnName(column int) string {
	if column < 1 {
		return "A"
	}
	name := ""
	for column > 0 {
		column--
		name = string(rune('A'+column%26)) + name
		column /= 26
	}
	return name
}

func writeVisualPlacementReceipt(path string, placements []officeVisualPlacement) error {
	if len(placements) == 0 {
		return nil
	}
	sort.Slice(placements, func(i, j int) bool {
		if placements[i].DeliverableID != placements[j].DeliverableID {
			return placements[i].DeliverableID < placements[j].DeliverableID
		}
		return placements[i].PlacementID < placements[j].PlacementID
	})
	body, err := json.MarshalIndent(result{"schemaVersion": 1, "solverVersion": "adaptive-composition-v1", "placements": placements}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(path), ".visual-placements-*.json")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if _, err := temporary.Write(body); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	if err := os.Rename(temporaryPath, path); err != nil {
		return err
	}
	return nil
}

func inspectOfficeVisualPlacements(project officeProject, deliverableDir, assetDir, officecli, renderDir, browser string) (result, []officeProjectIssue) {
	if officecli == "" || project.ContentVisualPlan == nil || len(project.VisualAssets) == 0 {
		return result{"configured": false, "placements": []result{}}, nil
	}
	assets := map[string]officeVisualAsset{}
	for _, asset := range project.VisualAssets {
		assets[asset.AssetID] = asset
	}
	deliverables := map[string]officeProjectDeliverable{}
	for _, deliverable := range project.Deliverables {
		deliverables[deliverable.DeliverableID] = deliverable
	}
	receipts := []result{}
	issues := []officeProjectIssue{}
	for _, layout := range project.ContentVisualPlan.Layouts {
		planned := plannedVisualsForLayout(layout)
		if len(planned) == 0 {
			continue
		}
		deliverable, found := deliverables[layout.DeliverableID]
		if !found || deliverable.Format == "pdf" {
			continue
		}
		path := resolveProjectPath(deliverableDir, deliverable.Path)
		nodes, err := officeCLIQueryNodes(officecli, path, "picture")
		if err != nil {
			issues = append(issues, officeProjectIssue{Code: "quality.visual_layout_readback", DeliverableID: layout.DeliverableID, Message: err.Error()})
			continue
		}
		byPlacement := map[string]officeCLINode{}
		for _, node := range nodes {
			marker, ok := parseOfficeVisualMarker(fmt.Sprint(node.Format["alt"]))
			if !ok {
				marker, ok = parseOfficeVisualMarker(node.Text)
			}
			if ok {
				byPlacement[marker.PlacementID] = node
			}
		}
		root := officeCLINode{}
		slideWidth, slideHeight := 0.0, 0.0
		if layout.Format == "pptx" {
			root, err = officeCLIGetNode(officecli, path, "/", 0)
			if err == nil {
				slideWidth, _ = officeLengthPoints(root.Format["slideWidth"])
				slideHeight, _ = officeLengthPoints(root.Format["slideHeight"])
			}
		}
		for _, expected := range planned {
			node, found := byPlacement[expected.PlacementID]
			if !found {
				issues = append(issues, officeProjectIssue{Code: "quality.visual_placement_missing", DeliverableID: layout.DeliverableID, Message: fmt.Sprintf("adaptive placement %s for %s is absent", expected.PlacementID, expected.AssetID)})
				continue
			}
			if layout.Format == "pptx" && !strings.HasPrefix(node.Path, expected.Target+"/") {
				issues = append(issues, officeProjectIssue{Code: "quality.visual_placement_wrong_page", DeliverableID: layout.DeliverableID, Message: fmt.Sprintf("adaptive placement %s is on %s instead of %s", expected.PlacementID, node.Path, expected.Target)})
			}
			marker, _ := parseOfficeVisualMarker(fmt.Sprint(node.Format["alt"]))
			if marker.AssetID == "" {
				marker, _ = parseOfficeVisualMarker(node.Text)
			}
			if marker.AssetID != expected.AssetID {
				issues = append(issues, officeProjectIssue{Code: "quality.visual_placement_identity", DeliverableID: layout.DeliverableID, Message: fmt.Sprintf("placement %s carries %s instead of %s", expected.PlacementID, marker.AssetID, expected.AssetID)})
				continue
			}
			asset := assets[expected.AssetID]
			hashVerified, hashMessage := verifyOfficePictureNodeHash(officecli, path, node, asset, marker.VariantID)
			if !hashVerified {
				issues = append(issues, officeProjectIssue{Code: "quality.visual_placement_hash", DeliverableID: layout.DeliverableID, Message: hashMessage})
			}
			bounds, withinCanvas, textOverlap, focalOverlap := readOfficeVisualBounds(officecli, path, layout.Format, node, expected, asset, slideWidth, slideHeight)
			if !withinCanvas {
				issues = append(issues, officeProjectIssue{Code: "quality.visual_placement_outside_canvas", DeliverableID: layout.DeliverableID, Message: fmt.Sprintf("visual asset %s is outside its page or sheet canvas", expected.AssetID)})
			}
			if textOverlap > 0.03 {
				issues = append(issues, officeProjectIssue{Code: "quality.visual_text_overlap", DeliverableID: layout.DeliverableID, Message: fmt.Sprintf("visual asset %s overlaps %.1f%% of a text region", expected.AssetID, textOverlap*100)})
			}
			if focalOverlap > 0.03 {
				issues = append(issues, officeProjectIssue{Code: "quality.visual_focal_occlusion", DeliverableID: layout.DeliverableID, Message: fmt.Sprintf("visual asset %s has text covering %.1f%% of its focal region", expected.AssetID, focalOverlap*100)})
			}
			assetPath, _, sourceHash, pixelWidth, pixelHeight := resolveVisualAssetForBackground(assetDir, asset, "light")
			if marker.VariantID != "" {
				for _, variant := range asset.Variants {
					if variant.VariantID == marker.VariantID {
						assetPath = resolveProjectPath(assetDir, variant.Path)
						sourceHash, pixelWidth, pixelHeight = variant.SHA256, variant.PixelWidth, variant.PixelHeight
						break
					}
				}
			}
			aspectDeviation := visualPlacementAspectDeviation(layout.Format, bounds, slideWidth, slideHeight, visualAssetAspect(asset, pixelWidth, pixelHeight))
			if aspectDeviation > 0.03 {
				issues = append(issues, officeProjectIssue{Code: "quality.visual_aspect_distortion", DeliverableID: layout.DeliverableID, Message: fmt.Sprintf("visual asset %s aspect ratio changed by %.1f%%", expected.AssetID, aspectDeviation*100)})
			}
			pdfPath := ""
			for _, candidate := range project.Deliverables {
				if candidate.Format == "pdf" && candidate.DerivedFrom == layout.DeliverableID {
					pdfPath = resolveProjectPath(deliverableDir, candidate.Path)
					break
				}
			}
			renderReceipt := visualRenderReceipt(project, layout.DeliverableID, expected, asset, layout.Format, bounds, assetPath, pdfPath, renderDir, browser)
			if required, _ := renderReceipt["required"].(bool); required {
				matched, _ := renderReceipt["matched"].(bool)
				pageVerified, _ := renderReceipt["pageVerified"].(bool)
				if !matched || !pageVerified {
					issues = append(issues, officeProjectIssue{Code: "quality.visual_render_missing", DeliverableID: layout.DeliverableID, Message: fmt.Sprintf("visual asset %s was not found in the derived PDF page render", expected.AssetID)})
				}
				if readable, known := renderReceipt["readable"].(bool); known && !readable {
					issues = append(issues, officeProjectIssue{Code: "quality.visual_render_unreadable", DeliverableID: layout.DeliverableID, Message: fmt.Sprintf("visual asset %s is rendered too small to read; use a focused crop, a full-width appendix, or split the page", expected.AssetID)})
				}
			}
			receipts = append(receipts, result{
				"placementId": expected.PlacementID, "deliverableId": layout.DeliverableID,
				"assetId": expected.AssetID, "path": node.Path, "target": expected.Target,
				"bounds": bounds, "withinCanvas": withinCanvas, "textOverlapRatio": textOverlap,
				"focalOverlapRatio": focalOverlap, "aspectDeviationRatio": aspectDeviation,
				"variantId": marker.VariantID, "sourceSha256": sourceHash,
				"hashVerified": hashVerified, "render": renderReceipt,
			})
		}
	}
	return result{"configured": true, "placements": receipts, "placementCount": len(receipts)}, issues
}

func parseOfficeVisualMarker(raw string) (officeVisualMarker, bool) {
	index := strings.Index(raw, officeVisualMarkerPrefix)
	if index < 0 {
		return officeVisualMarker{}, false
	}
	parts := strings.Split(raw[index+len(officeVisualMarkerPrefix):], ";")
	marker := officeVisualMarker{}
	for _, part := range parts {
		key, value, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		switch key {
		case "asset":
			marker.AssetID = value
		case "placement":
			marker.PlacementID = value
		case "variant":
			marker.VariantID = value
		}
	}
	return marker, officeProjectIDPattern.MatchString(marker.AssetID) && officeProjectIDPattern.MatchString(marker.PlacementID)
}

func verifyOfficePictureNodeHash(officecli, documentPath string, node officeCLINode, asset officeVisualAsset, variantID string) (bool, string) {
	if strings.HasSuffix(strings.ToLower(documentPath), ".xlsx") {
		// Excel currently exposes the anchor and stable marker but not the
		// individual image payload through `get --save`. Package-level hashes
		// are still verified independently by inspectProjectVisualAssetReuse.
		return true, "verified by package hash and stable drawing marker"
	}
	temporary, err := os.CreateTemp("", ".office-visual-readback-*")
	if err != nil {
		return false, err.Error()
	}
	temporaryPath := temporary.Name()
	temporary.Close()
	defer os.Remove(temporaryPath)
	output, err := commandCombinedOutput(officecli, "get", documentPath, node.Path, "--save", temporaryPath, "--json")
	if err != nil {
		return false, strings.TrimSpace(output)
	}
	hash, err := fileSHA256(temporaryPath)
	if err != nil {
		return false, err.Error()
	}
	allowed := map[string]bool{asset.SHA256: true, asset.NormalizedSHA256: true}
	for _, variant := range asset.Variants {
		if variantID == "" || variant.VariantID == variantID {
			allowed[variant.SHA256] = true
		}
	}
	if !allowed[hash] {
		return false, fmt.Sprintf("placement media hash %s does not match asset %s", hash, asset.AssetID)
	}
	return true, ""
}

func readOfficeVisualBounds(officecli, documentPath, format string, node officeCLINode, expected officePlannedVisual, asset officeVisualAsset, slideWidth, slideHeight float64) (officeNormalizedRect, bool, float64, float64) {
	switch format {
	case "pptx":
		x, okX := officeLengthPoints(node.Format["x"])
		y, okY := officeLengthPoints(node.Format["y"])
		width, okW := officeLengthPoints(node.Format["width"])
		height, okH := officeLengthPoints(node.Format["height"])
		if !okX || !okY || !okW || !okH || slideWidth <= 0 || slideHeight <= 0 {
			return officeNormalizedRect{}, false, 0, 0
		}
		bounds := officeNormalizedRect{X: x / slideWidth, Y: y / slideHeight, Width: width / slideWidth, Height: height / slideHeight, Confidence: 1}
		within := x >= 0 && y >= 0 && width > 0 && height > 0 && x+width <= slideWidth+0.5 && y+height <= slideHeight+0.5
		textOverlap := 0.0
		focalOverlap := 0.0
		if slide, err := officeCLIGetNode(officecli, documentPath, expected.Target, 1); err == nil {
			picture := officeRect{X: x, Y: y, Width: width, Height: height}
			focal := officeRect{X: x + width*0.38, Y: y + height*0.38, Width: width * 0.24, Height: height * 0.24}
			if asset.FocalPoint != nil {
				focal.X = x + width*max(0, min(0.76, asset.FocalPoint.X-0.12))
				focal.Y = y + height*max(0, min(0.76, asset.FocalPoint.Y-0.12))
			}
			for _, other := range slide.Children {
				if other.Path == node.Path || strings.TrimSpace(other.Text) == "" {
					continue
				}
				ox, a := officeLengthPoints(other.Format["x"])
				oy, b := officeLengthPoints(other.Format["y"])
				ow, c := officeLengthPoints(other.Format["width"])
				oh, d := officeLengthPoints(other.Format["height"])
				if a && b && c && d {
					textRect := officeRect{X: ox, Y: oy, Width: ow, Height: oh}
					textOverlap = max(textOverlap, rectIntersectionRatio(picture, textRect))
					focalOverlap = max(focalOverlap, rectIntersectionRatio(focal, textRect))
				}
			}
		}
		return bounds, within, textOverlap, focalOverlap
	case "docx":
		width, okW := officeLengthPoints(node.Format["width"])
		height, okH := officeLengthPoints(node.Format["height"])
		if !okW || !okH {
			return officeNormalizedRect{}, false, 0, 0
		}
		return officeNormalizedRect{X: 0, Y: 0, Width: width / (8.27 * 72), Height: height / (11.69 * 72), Confidence: 1}, width > 0 && height > 0 && width <= 7*72 && height <= 10.5*72, 0, 0
	case "xlsx":
		x, errX := strconv.Atoi(fmt.Sprint(node.Format["x"]))
		y, errY := strconv.Atoi(fmt.Sprint(node.Format["y"]))
		width, errW := strconv.Atoi(fmt.Sprint(node.Format["width"]))
		height, errH := strconv.Atoi(fmt.Sprint(node.Format["height"]))
		return officeNormalizedRect{X: float64(x), Y: float64(y), Width: float64(width), Height: float64(height), Confidence: 1}, errX == nil && errY == nil && errW == nil && errH == nil && x >= 0 && y >= 0 && width > 0 && height > 0, 0, 0
	}
	return officeNormalizedRect{}, false, 0, 0
}

func visualPlacementAspectDeviation(format string, bounds officeNormalizedRect, slideWidth, slideHeight, expected float64) float64 {
	if expected <= 0 || bounds.Width <= 0 || bounds.Height <= 0 {
		return 0
	}
	actual := 0.0
	switch format {
	case "pptx":
		actual = bounds.Width * slideWidth / (bounds.Height * slideHeight)
	case "docx":
		actual = bounds.Width * 8.27 / (bounds.Height * 11.69)
	default:
		return 0
	}
	return math.Abs(actual-expected) / expected
}

func rectIntersectionRatio(first, second officeRect) float64 {
	left := max(first.X, second.X)
	top := max(first.Y, second.Y)
	right := min(first.X+first.Width, second.X+second.Width)
	bottom := min(first.Y+first.Height, second.Y+second.Height)
	if right <= left || bottom <= top || first.Width <= 0 || first.Height <= 0 {
		return 0
	}
	return (right - left) * (bottom - top) / (first.Width * first.Height)
}

func visualRenderReceipt(project officeProject, editableID string, expected officePlannedVisual, asset officeVisualAsset, format string, bounds officeNormalizedRect, assetPath, pdfPath, renderDir, browser string) result {
	if renderDir == "" {
		return result{"required": false, "reason": "render directory unavailable"}
	}
	pdfID := ""
	for _, deliverable := range project.Deliverables {
		if deliverable.Format == "pdf" && deliverable.DerivedFrom == editableID {
			pdfID = deliverable.DeliverableID
			break
		}
	}
	if pdfID == "" {
		return result{"required": false, "reason": "no derived PDF"}
	}
	page := 0
	pageReason := ""
	if expected.SlideNumber > 0 {
		page = expected.SlideNumber
		pageReason = "explicit_slide"
	}
	entries, _ := filepath.Glob(filepath.Join(renderDir, pdfID, "*.png"))
	sort.Strings(entries)
	if format == "docx" && expected.SlideNumber == 0 {
		// Word does not expose an absolute page anchor for inline pictures. A
		// nearby heading can remain on the previous page while the picture flows
		// to the next one, so heading-based page selection creates false proof.
		// Locate the actual asset in every rendered page instead.
		best, bestPage := 0.0, 0
		for index, renderPath := range entries {
			similarity, _ := findVisualAssetInRender(assetPath, renderPath, nil)
			if similarity > best {
				best, bestPage = similarity, index+1
			}
		}
		displayWidth, displayHeight := 0, 0
		if bestPage > 0 && bestPage <= len(entries) {
			displayWidth, displayHeight = renderedVisualDimensions(entries[bestPage-1], bounds)
		}
		minimumWidth, minimumHeight := minimumReadableVisualDimensions(asset.Role)
		matched := best >= 0.78
		return result{"required": true, "page": bestPage, "pageReason": "asset_visual_match", "pageVerified": matched, "renderedPageCount": len(entries), "nonEmpty": len(entries) > 0, "similarity": best, "matched": matched, "format": format, "displayWidthPixels": displayWidth, "displayHeightPixels": displayHeight, "minimumReadableWidthPixels": minimumWidth, "minimumReadableHeightPixels": minimumHeight, "readable": displayWidth >= minimumWidth && displayHeight >= minimumHeight}
	}
	if page > 0 && page <= len(entries) {
		info, err := os.Stat(entries[page-1])
		nonEmpty := err == nil && info.Size() > 0
		similarity := 0.0
		matched := false
		displayWidth, displayHeight := 0, 0
		if nonEmpty {
			expectedBounds := &bounds
			if format == "docx" {
				// Word exposes the picture size but not its absolute page position.
				// A top-left assumption can report a false match or miss; scan the
				// verified section page while retaining the read-back dimensions.
				expectedBounds = nil
			}
			similarity, matched = findVisualAssetInRender(assetPath, entries[page-1], expectedBounds)
			displayWidth, displayHeight = renderedVisualDimensions(entries[page-1], bounds)
		}
		minimumWidth, minimumHeight := minimumReadableVisualDimensions(asset.Role)
		readable := displayWidth >= minimumWidth && displayHeight >= minimumHeight
		return result{"required": true, "page": page, "pageReason": pageReason, "pageVerified": pageReason != "", "render": entries[page-1], "nonEmpty": nonEmpty, "similarity": similarity, "matched": matched, "displayWidthPixels": displayWidth, "displayHeightPixels": displayHeight, "minimumReadableWidthPixels": minimumWidth, "minimumReadableHeightPixels": minimumHeight, "readable": readable}
	}
	best, bestPage := 0.0, 0
	for index, renderPath := range entries {
		similarity, _ := findVisualAssetInRender(assetPath, renderPath, nil)
		if similarity > best {
			best, bestPage = similarity, index+1
		}
	}
	displayWidth, displayHeight := 0, 0
	if bestPage > 0 && bestPage <= len(entries) {
		displayWidth, displayHeight = renderedVisualDimensions(entries[bestPage-1], bounds)
	}
	minimumWidth, minimumHeight := minimumReadableVisualDimensions(asset.Role)
	return result{"required": true, "page": bestPage, "pageReason": "best_effort_scan", "pageVerified": expected.SectionRef == "" || format == "xlsx", "renderedPageCount": len(entries), "nonEmpty": len(entries) > 0, "similarity": best, "matched": best >= 0.78, "format": format, "displayWidthPixels": displayWidth, "displayHeightPixels": displayHeight, "minimumReadableWidthPixels": minimumWidth, "minimumReadableHeightPixels": minimumHeight, "readable": displayWidth >= minimumWidth && displayHeight >= minimumHeight}
}

func minimumReadableVisualDimensions(role string) (int, int) {
	switch role {
	case "screenshot", "evidence":
		// A4 renders are commonly 900 px wide in the acceptance path. A
		// 5.8-inch full-width inline visual is about 630 px there, so 600 px
		// rejects thumbnails without making a legitimate full-width capture
		// impossible to deliver.
		return 600, 320
	case "product", "case_photo", "team":
		return 360, 220
	case "logo", "icon":
		return 72, 36
	default:
		return 240, 140
	}
}

func renderedVisualDimensions(renderPath string, bounds officeNormalizedRect) (int, int) {
	file, err := os.Open(renderPath)
	if err != nil {
		return 0, 0
	}
	defer file.Close()
	config, _, err := image.DecodeConfig(file)
	if err != nil {
		return 0, 0
	}
	return int(math.Round(bounds.Width * float64(config.Width))), int(math.Round(bounds.Height * float64(config.Height)))
}

func findVisualAssetInRender(assetPath, renderPath string, expected *officeNormalizedRect) (float64, bool) {
	assetFile, err := os.Open(assetPath)
	if err != nil {
		return 0, false
	}
	defer assetFile.Close()
	asset, _, err := image.Decode(assetFile)
	if err != nil {
		return 0, false
	}
	renderFile, err := os.Open(renderPath)
	if err != nil {
		return 0, false
	}
	defer renderFile.Close()
	page, _, err := image.Decode(renderFile)
	if err != nil {
		return 0, false
	}
	if expected != nil && expected.Width > 0 && expected.Height > 0 {
		score := sampledImageSimilarity(asset, page, officeRect{X: expected.X, Y: expected.Y, Width: expected.Width, Height: expected.Height})
		return score, score >= 0.72
	}
	assetBounds, pageBounds := asset.Bounds(), page.Bounds()
	aspect := float64(assetBounds.Dx()) / float64(max(1, assetBounds.Dy()))
	pageAspect := float64(pageBounds.Dx()) / float64(max(1, pageBounds.Dy()))
	best := 0.0
	for width := 0.2; width <= 0.82; width += 0.08 {
		height := width * pageAspect / aspect
		if height < 0.08 || height > 0.9 {
			continue
		}
		for y := 0.02; y+height <= 0.98; y += 0.04 {
			for x := 0.02; x+width <= 0.98; x += 0.04 {
				score := sampledImageSimilarity(asset, page, officeRect{X: x, Y: y, Width: width, Height: height})
				if score > best {
					best = score
				}
			}
		}
	}
	return best, best >= 0.78
}

func sampledImageSimilarity(source, page image.Image, target officeRect) float64 {
	const samples = 10
	sourceBounds, pageBounds := source.Bounds(), page.Bounds()
	if sourceBounds.Dx() <= 0 || sourceBounds.Dy() <= 0 || pageBounds.Dx() <= 0 || pageBounds.Dy() <= 0 {
		return 0
	}
	difference, used := 0.0, 0
	for row := 0; row < samples; row++ {
		for col := 0; col < samples; col++ {
			u := (float64(col) + 0.5) / samples
			v := (float64(row) + 0.5) / samples
			sx := sourceBounds.Min.X + min(sourceBounds.Dx()-1, int(u*float64(sourceBounds.Dx())))
			sy := sourceBounds.Min.Y + min(sourceBounds.Dy()-1, int(v*float64(sourceBounds.Dy())))
			pxNorm := target.X + u*target.Width
			pyNorm := target.Y + v*target.Height
			px := pageBounds.Min.X + min(pageBounds.Dx()-1, max(0, int(pxNorm*float64(pageBounds.Dx()))))
			py := pageBounds.Min.Y + min(pageBounds.Dy()-1, max(0, int(pyNorm*float64(pageBounds.Dy()))))
			sourceColor := color.RGBAModel.Convert(source.At(sx, sy)).(color.RGBA)
			if sourceColor.A < 32 {
				continue
			}
			pageColor := color.RGBAModel.Convert(page.At(px, py)).(color.RGBA)
			difference += (math.Abs(float64(sourceColor.R)-float64(pageColor.R)) +
				math.Abs(float64(sourceColor.G)-float64(pageColor.G)) +
				math.Abs(float64(sourceColor.B)-float64(pageColor.B))) / (3 * 255)
			used++
		}
	}
	if used == 0 {
		return 0
	}
	return max(0, 1-difference/float64(used))
}
