package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// The extensions in this file remain part of OfficeProject v1. They are
// optional so existing clients keep working, while new projects can opt into
// stronger local acceptance and incremental-update contracts without creating
// a second project model.

type officeEnterpriseMemory struct {
	SchemaVersion int      `json:"schemaVersion"`
	MemoryID      string   `json:"memoryId"`
	Version       string   `json:"version"`
	Definition    string   `json:"definition"`
	SHA256        string   `json:"sha256"`
	SourceRefs    []string `json:"sourceRefs"`
}

// MaterialBundle keeps every local input on the same OfficeProject track. It
// only references source summaries already present in sources; raw bytes and
// local paths remain local and are never duplicated into the planning payload.
type officeMaterialBundle struct {
	SchemaVersion int                        `json:"schemaVersion"`
	BundleID      string                     `json:"bundleId"`
	Items         []officeMaterialBundleItem `json:"items"`
	Relations     []officeMaterialRelation   `json:"relations,omitempty"`
}

type officeMaterialBundleItem struct {
	MaterialID     string   `json:"materialId"`
	SourceRef      string   `json:"sourceRef"`
	Kind           string   `json:"kind"`
	Role           string   `json:"role"`
	Period         string   `json:"period,omitempty"`
	Version        string   `json:"version,omitempty"`
	ExtractedKinds []string `json:"extractedKinds"`
	Confidence     float64  `json:"confidence"`
}

type officeMaterialRelation struct {
	RelationID string `json:"relationId"`
	FromID     string `json:"fromId"`
	ToID       string `json:"toId"`
	Kind       string `json:"kind"`
}

type officeVisualAsset struct {
	AssetID               string                     `json:"assetId"`
	SourceRef             string                     `json:"sourceRef"`
	Path                  string                     `json:"path"`
	SHA256                string                     `json:"sha256"`
	NormalizedPath        string                     `json:"normalizedPath,omitempty"`
	NormalizedSHA256      string                     `json:"normalizedSha256,omitempty"`
	MediaKind             string                     `json:"mediaKind"`
	Role                  string                     `json:"role"`
	AssetClass            string                     `json:"assetClass"`
	ApprovalStatus        string                     `json:"approvalStatus"`
	SourceLocator         string                     `json:"sourceLocator"`
	Occurrences           []officeAssetOccurrence    `json:"occurrences,omitempty"`
	PixelWidth            *int                       `json:"pixelWidth,omitempty"`
	PixelHeight           *int                       `json:"pixelHeight,omitempty"`
	NormalizedPixelWidth  *int                       `json:"normalizedPixelWidth,omitempty"`
	NormalizedPixelHeight *int                       `json:"normalizedPixelHeight,omitempty"`
	Orientation           string                     `json:"orientation"`
	Background            string                     `json:"background,omitempty"`
	Subject               string                     `json:"subject,omitempty"`
	FocalPoint            *officeNormalizedPoint     `json:"focalPoint,omitempty"`
	TextSafeRegions       []officeNormalizedRect     `json:"textSafeRegions,omitempty"`
	Operations            []string                   `json:"operations,omitempty"`
	Variants              []officeVisualAssetVariant `json:"variants,omitempty"`
	Quality               *officeVisualAssetQuality  `json:"quality,omitempty"`
	PreferredOnLight      string                     `json:"preferredOnLight,omitempty"`
	PreferredOnDark       string                     `json:"preferredOnDark,omitempty"`
}

type officeAssetOccurrence struct {
	SourceRef     string `json:"sourceRef"`
	SourceLocator string `json:"sourceLocator"`
	Page          *int   `json:"page,omitempty"`
	Caption       string `json:"caption,omitempty"`
	NearbyText    string `json:"nearbyText,omitempty"`
	Element       string `json:"element,omitempty"`
}

type officeVisualAssetVariant struct {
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

type officeVisualAssetQuality struct {
	SharpnessScore            float64  `json:"sharpnessScore"`
	MinimumRecommendedWidth   int      `json:"minimumRecommendedWidth"`
	MinimumRecommendedHeight  int      `json:"minimumRecommendedHeight"`
	LowResolution             bool     `json:"lowResolution"`
	BackgroundCutoutAvailable bool     `json:"backgroundCutoutAvailable"`
	RiskCodes                 []string `json:"riskCodes"`
}

type officeNormalizedPoint struct {
	X          float64 `json:"x"`
	Y          float64 `json:"y"`
	Confidence float64 `json:"confidence"`
}

type officeNormalizedRect struct {
	X          float64 `json:"x"`
	Y          float64 `json:"y"`
	Width      float64 `json:"width"`
	Height     float64 `json:"height"`
	Confidence float64 `json:"confidence"`
}

// ContentVisualPlan is the shared editorial and adaptive-layout contract.
// Word, Excel and PowerPoint implement one narrative and one set of facts.
// User and brand constraints drive composition; no fixed template catalogue,
// OOXML or absolute layout coordinates are part of the semantic plan.
type officeContentVisualPlan struct {
	SchemaVersion    int                        `json:"schemaVersion"`
	PlanID           string                     `json:"planId"`
	Narrative        []officeNarrativeSection   `json:"narrative"`
	Layouts          []officeDeliverableLayout  `json:"layouts"`
	SemanticColors   *officeSemanticColorPolicy `json:"semanticColors,omitempty"`
	RefinementPolicy officeRefinementPolicy     `json:"refinementPolicy"`
}

// Semantic colors express business meaning without prescribing concrete hex
// values. The verified customer theme remains the only color-token authority;
// this policy only prevents one accent from silently meaning both success and
// risk inside the same delivery.
type officeSemanticColorPolicy struct {
	Primary  string `json:"primary"`
	Positive string `json:"positive"`
	Warning  string `json:"warning"`
	Risk     string `json:"risk"`
	Neutral  string `json:"neutral"`
}

type officeNarrativeSection struct {
	SectionID                string   `json:"sectionId"`
	Role                     string   `json:"role"`
	Headline                 string   `json:"headline"`
	Purpose                  string   `json:"purpose"`
	FactRefs                 []string `json:"factRefs"`
	RepresentationChoiceRefs []string `json:"representationChoiceRefs"`
	Order                    int      `json:"order"`
}

type officeDeliverableLayout struct {
	DeliverableID string                     `json:"deliverableId"`
	Format        string                     `json:"format"`
	LayoutIntent  officeAdaptiveLayoutIntent `json:"layoutIntent"`
	Density       string                     `json:"density"`
	Overflow      string                     `json:"overflow"`
	Blocks        []officeLayoutBlock        `json:"blocks"`
	Slides        []officePresentationSlide  `json:"slides,omitempty"`
}

// Slide claims are semantic page contracts, not coordinates or a fixed
// template. They let the local runtime prove that every generated slide has a
// visible conclusion, supporting facts, an intentional visual form and a
// stable reading hierarchy before the package can be called deliverable.
type officePresentationSlide struct {
	SlideNumber int      `json:"slideNumber"`
	Role        string   `json:"role"`
	Conclusion  string   `json:"conclusion"`
	FactRefs    []string `json:"factRefs,omitempty"`
	VisualForm  string   `json:"visualForm"`
	Hierarchy   []string `json:"hierarchy"`
	ColorRole   string   `json:"colorRole"`
	AllowSparse bool     `json:"allowSparse,omitempty"`
	AssetRefs   []string `json:"assetRefs,omitempty"`
}

type officeAdaptiveLayoutIntent struct {
	Rationale          string   `json:"rationale"`
	ReadingFlow        string   `json:"readingFlow"`
	Hierarchy          string   `json:"hierarchy"`
	Composition        string   `json:"composition"`
	ConstraintRefs     []string `json:"constraintRefs"`
	AdaptationRules    []string `json:"adaptationRules"`
	CompositionDrivers []string `json:"compositionDrivers,omitempty"`
}

type officeLayoutBlock struct {
	BlockID         string   `json:"blockId"`
	SectionRef      string   `json:"sectionRef"`
	Kind            string   `json:"kind"`
	LayoutRole      string   `json:"layoutRole"`
	Importance      string   `json:"importance"`
	FactRefs        []string `json:"factRefs"`
	VisualForm      string   `json:"visualForm,omitempty"`
	SelectionReason string   `json:"selectionReason,omitempty"`
	ColorRole       string   `json:"colorRole,omitempty"`
	AssetRefs       []string `json:"assetRefs,omitempty"`
	AssetPurpose    string   `json:"assetPurpose,omitempty"`
	AllowSparse     bool     `json:"allowSparse,omitempty"`
}

type officeRefinementPolicy struct {
	MaxPasses            int      `json:"maxPasses"`
	CandidateStrategy    string   `json:"candidateStrategy"`
	MandatoryDimensions  []string `json:"mandatoryDimensions"`
	DeterministicRepairs []string `json:"deterministicRepairs"`
}

type officeEnterpriseMemoryDefinition struct {
	SchemaVersion        int                                `json:"schemaVersion"`
	MemoryID             string                             `json:"memoryId"`
	Version              string                             `json:"version"`
	Terminology          []officeEnterpriseTerm             `json:"terminology"`
	OrganizationFacts    []officeEnterpriseFact             `json:"organizationFacts"`
	RequiredStatements   []officeEnterpriseStatement        `json:"requiredStatements"`
	ApprovedPreferences  []officeEnterprisePreference       `json:"approvedPreferences,omitempty"`
	ApprovedVisualAssets []officeEnterpriseVisualAsset      `json:"approvedVisualAssets,omitempty"`
	VisualPreferences    []officeEnterpriseVisualPreference `json:"visualPreferences,omitempty"`
	ApprovedCompositions []officeEnterpriseComposition      `json:"approvedCompositions,omitempty"`
	Formatting           officeEnterpriseFormatting         `json:"formatting"`
}

type officeEnterpriseVisualAsset struct {
	AssetID   string `json:"assetId"`
	Role      string `json:"role"`
	Scope     string `json:"scope"`
	SourceRef string `json:"sourceRef"`
	Authority string `json:"authority"`
}

type officeEnterpriseVisualPreference struct {
	PreferenceID string `json:"preferenceId"`
	Kind         string `json:"kind"`
	Value        string `json:"value"`
	Scope        string `json:"scope"`
	SourceRef    string `json:"sourceRef"`
	Authority    string `json:"authority"`
}

type officeEnterpriseComposition struct {
	CompositionID string   `json:"compositionId"`
	ContentRole   string   `json:"contentRole"`
	Description   string   `json:"description"`
	AssetRefs     []string `json:"assetRefs"`
	Scope         string   `json:"scope"`
	SourceRef     string   `json:"sourceRef"`
	Authority     string   `json:"authority"`
}

type officeEnterprisePreference struct {
	PreferenceID string `json:"preferenceId"`
	Key          string `json:"key"`
	Value        string `json:"value"`
	Scope        string `json:"scope"`
	SourceRef    string `json:"sourceRef"`
	Authority    string `json:"authority"`
}

type officeEnterpriseTerm struct {
	Term      string   `json:"term"`
	Preferred string   `json:"preferred"`
	Aliases   []string `json:"aliases"`
	SourceRef string   `json:"sourceRef"`
	Authority string   `json:"authority"`
}

type officeEnterpriseFact struct {
	MemoryFactID string          `json:"memoryFactId"`
	Key          string          `json:"key"`
	Value        json.RawMessage `json:"value"`
	Unit         string          `json:"unit,omitempty"`
	SourceRef    string          `json:"sourceRef"`
	Authority    string          `json:"authority"`
	Confidence   float64         `json:"confidence"`
}

type officeEnterpriseStatement struct {
	StatementID string `json:"statementId"`
	Text        string `json:"text"`
	Scope       string `json:"scope"`
	SourceRef   string `json:"sourceRef"`
}

type officeEnterpriseFormatting struct {
	DateFormat       string `json:"dateFormat,omitempty"`
	CurrencyFormat   string `json:"currencyFormat,omitempty"`
	PercentageFormat string `json:"percentageFormat,omitempty"`
	NumberFormat     string `json:"numberFormat,omitempty"`
}

// Evidence bindings close one supplied fact over one visible representation.
// A chart additionally binds an Office object path; a diagram binds the shared
// DiagramSpec identity. This keeps diagrams inside the same evidence system.
type officeEvidenceBinding struct {
	EvidenceID             string  `json:"evidenceId"`
	FactID                 string  `json:"factId"`
	DeliverableID          string  `json:"deliverableId"`
	Representation         string  `json:"representation"`
	RepresentationChoiceID string  `json:"representationChoiceId,omitempty"`
	Purpose                string  `json:"purpose"`
	Kind                   string  `json:"kind"`
	Pattern                string  `json:"pattern,omitempty"`
	ObjectPath             string  `json:"objectPath,omitempty"`
	DiagramID              string  `json:"diagramId,omitempty"`
	SourceRef              string  `json:"sourceRef,omitempty"`
	SourceObjectPath       string  `json:"sourceObjectPath,omitempty"`
	SourceScale            float64 `json:"sourceScale,omitempty"`
	SeriesIndex            *int    `json:"seriesIndex,omitempty"`
	SeriesName             string  `json:"seriesName,omitempty"`
	ValueIndex             *int    `json:"valueIndex,omitempty"`
	Category               string  `json:"category,omitempty"`
	FormulaPath            string  `json:"formulaPath,omitempty"`
	FormulaPattern         string  `json:"formulaPattern,omitempty"`
}

type officeQualityPolicy struct {
	OfficeIssueReadback        bool     `json:"officeIssueReadback"`
	BlockSeverities            []string `json:"blockSeverities,omitempty"`
	BlockSubtypes              []string `json:"blockSubtypes,omitempty"`
	EvidenceTraceability       bool     `json:"evidenceTraceability"`
	CompleteCoreChoiceEvidence bool     `json:"completeCoreChoiceEvidence,omitempty"`
	FidelityPreservation       bool     `json:"fidelityPreservation"`
	LivingDocumentImpact       bool     `json:"livingDocumentImpact"`
	ForbiddenOutputPhrases     []string `json:"forbiddenOutputPhrases,omitempty"`
	RequireAdaptiveExpression  bool     `json:"requireAdaptiveExpression,omitempty"`
	RequirePaidGradeVisuals    bool     `json:"requirePaidGradeVisuals,omitempty"`
}

// These findings describe output that is factually misleading or visibly
// unusable. A quality-enabled OfficeProject must never be able to suppress
// them by accidentally omitting a warning severity or subtype from its policy.
// The configurable lists still allow projects to add stricter gates.
var mandatoryOfficeQualitySubtypes = map[string]bool{
	"low_contrast":                   true,
	"duplicate_bullet":               true,
	"font_substitution_risk":         true,
	"text_overflow":                  true,
	"off_slide_content":              true,
	"text_occlusion":                 true,
	"chart_category_series_mismatch": true,
	"chart_series_name_missing":      true,
	"chart_unit_missing":             true,
	"chart_axis_label_density":       true,
	"chart_axis_series_semantics":    true,
	"chart_percentage_axis_format":   true,
	"chart_threshold_missing":        true,
	"excel_print_layout":             true,
}

// buildDeliveryQualityAssessment collapses deterministic structure checks,
// rendered visual checks, fact/evidence checks, communication checks and
// editable-package checks into one user-facing delivery decision. Individual
// evidence remains in the receipt; this summary never replaces it.
func buildDeliveryQualityAssessment(project officeProject, issues []officeProjectIssue) result {
	dimensions := map[string]result{
		"structure":   {"status": "passed", "issues": []string{}},
		"visual":      {"status": "passed", "issues": []string{}},
		"facts":       {"status": "passed", "issues": []string{}},
		"expression":  {"status": "passed", "issues": []string{}},
		"editability": {"status": "passed", "issues": []string{}},
	}
	categoryFor := func(code string) string {
		switch {
		case strings.HasPrefix(code, "consistency."), strings.HasPrefix(code, "trace."):
			return "facts"
		case strings.HasPrefix(code, "quality.visual_"), strings.Contains(code, "sparse_layout"), strings.Contains(code, "blank_pages"), strings.Contains(code, "touches_edge"), strings.Contains(code, "missing_fonts"), strings.Contains(code, "font_substitution"), strings.Contains(code, "contrast"), strings.Contains(code, "text_"), strings.Contains(code, "print_sparse"):
			return "visual"
		case strings.HasPrefix(code, "quality.office_issue.chart_"), strings.HasPrefix(code, "quality.communication"), strings.HasPrefix(code, "confirmation."), strings.Contains(code, "internal_meta"), strings.Contains(code, "bullet"), strings.Contains(code, "reading_order"):
			return "expression"
		case strings.Contains(code, "editable"), strings.Contains(code, "fillable"), strings.Contains(code, "fidelity"), strings.Contains(code, "brand_"):
			return "editability"
		default:
			return "structure"
		}
	}
	status := "deliverable"
	for _, issue := range issues {
		category := categoryFor(issue.Code)
		entry := dimensions[category]
		codes := append(entry["issues"].([]string), issue.Code)
		entry["issues"] = codes
		if issue.Code == "consistency.warning" || strings.HasPrefix(issue.Code, "confirmation.") {
			entry["status"] = "needs_confirmation"
			if status == "deliverable" {
				status = "needs_confirmation"
			}
		} else {
			entry["status"] = "failed"
			status = "undeliverable"
		}
	}
	blockingReviews := []result{}
	if project.CommunicationIntent != nil {
		for _, review := range project.CommunicationIntent.HumanReviewPoints {
			if review.Blocking {
				blockingReviews = append(blockingReviews, result{"reviewId": review.ReviewID, "question": review.Question, "rationale": review.Rationale, "factRefs": review.FactRefs})
			}
		}
	}
	if len(blockingReviews) > 0 && status == "deliverable" {
		status = "needs_confirmation"
		dimensions["expression"]["status"] = "needs_confirmation"
	}
	deliveryClass := "technical_delivery"
	if status == "needs_confirmation" {
		deliveryClass = "requires_confirmation"
	} else if status == "undeliverable" {
		deliveryClass = "not_deliverable"
	}
	visualStatus := "passed"
	for _, dimensionName := range []string{"visual", "expression"} {
		dimensionStatus, _ := dimensions[dimensionName]["status"].(string)
		if dimensionStatus == "failed" {
			visualStatus = "failed"
			break
		}
		if dimensionStatus == "needs_confirmation" {
			visualStatus = "needs_confirmation"
		}
	}
	paidGradeRequested := project.QualityPolicy != nil && project.QualityPolicy.RequirePaidGradeVisuals
	return result{
		"status":                    status,
		"deliveryClass":             deliveryClass,
		"dimensions":                dimensions,
		"blockingHumanReviewPoints": blockingReviews,
		"formula":                   "structure + visual + facts + expression + editability",
		"visualEvidence": result{
			"requestedPaidGradeVisuals": paidGradeRequested,
			"automatedStatus":           visualStatus,
			"claimLevel":                "automated_technical_checks_only",
			"paidGradeVisualVerified":   false,
			"crossApplicationStatus":    "external_evidence_required",
			"humanVisualReviewRequired": paidGradeRequested,
		},
	}
}

// inspectCommunicationDecisionDepth verifies the decision content promised by
// CommunicationIntent without inventing consulting conclusions. Missing
// source facts become explicit confirmation points; supplied segmentation or
// scenario facts must not be silently dropped from the content plan.
func inspectCommunicationDecisionDepth(project officeProject) []officeProjectIssue {
	if project.QualityPolicy == nil || !project.QualityPolicy.RequirePaidGradeVisuals || project.CommunicationIntent == nil {
		return nil
	}
	issues := []officeProjectIssue{}
	if len(project.CommunicationIntent.ActionContract) == 0 {
		issues = append(issues, officeProjectIssue{
			Code:    "confirmation.action_contract_missing",
			Message: "paid-grade decision material needs at least one source-grounded action with an owner, timeframe and acceptance criterion",
		})
	}
	for _, action := range project.CommunicationIntent.ActionContract {
		if len(action.Milestones) == 0 || len(action.Resources) == 0 || len(action.Dependencies) == 0 ||
			strings.TrimSpace(action.Threshold) == "" || strings.TrimSpace(action.Escalation) == "" {
			issues = append(issues, officeProjectIssue{
				Code:    "confirmation.action_contract_incomplete",
				Message: fmt.Sprintf("action %s needs milestones, resources, dependencies, a measurable threshold and an escalation rule before external delivery", action.ActionID),
			})
		}
	}

	factTypes := map[string]string{}
	factKeys := map[string]string{}
	factDisplays := map[string]string{}
	for _, fact := range project.Facts {
		factTypes[fact.FactID] = strings.ToLower(strings.TrimSpace(fact.ValueType))
		factKeys[fact.FactID] = strings.ToLower(strings.TrimSpace(fact.Key))
		factDisplays[fact.FactID] = strings.TrimSpace(fact.Display)
	}
	quantitative := func(factID string) bool {
		switch factTypes[factID] {
		case "number", "percentage", "currency":
			return true
		default:
			// A single sourced risk statement can legitimately contain several
			// different units (for example backlog, weeks and workload). Preserve
			// that atomic statement while still requiring visible numeric evidence.
			return regexp.MustCompile(`(?:\d[\d,.]*\s*(?:%|天|周|月|年|个|名|小时)|(?:CNY|RMB|¥|￥)\s*\d)`).MatchString(factDisplays[factID])
		}
	}
	riskFacts := map[string]bool{}
	represented := map[string]bool{}
	if project.ContentVisualPlan != nil {
		for _, section := range project.ContentVisualPlan.Narrative {
			for _, factID := range section.FactRefs {
				represented[factID] = true
				if strings.EqualFold(section.Role, "risk") {
					riskFacts[factID] = true
				}
			}
		}
		for _, layout := range project.ContentVisualPlan.Layouts {
			for _, block := range layout.Blocks {
				for _, factID := range block.FactRefs {
					represented[factID] = true
					if block.VisualForm == "risk_matrix" || block.ColorRole == "risk" {
						riskFacts[factID] = true
					}
				}
			}
			for _, slide := range layout.Slides {
				for _, factID := range slide.FactRefs {
					represented[factID] = true
					if slide.VisualForm == "risk_matrix" || slide.ColorRole == "risk" {
						riskFacts[factID] = true
					}
				}
			}
		}
	}
	hasQuantitativeRisk := false
	for factID := range riskFacts {
		if quantitative(factID) {
			hasQuantitativeRisk = true
			break
		}
	}
	if len(riskFacts) == 0 || !hasQuantitativeRisk {
		issues = append(issues, officeProjectIssue{
			Code:    "confirmation.quantitative_risk_evidence_missing",
			Message: "risk judgements need source-backed capacity, backlog, cycle-time, demand or workload evidence; confirm the missing inputs instead of inventing values",
		})
	}

	if project.Goal.DeliveryScenario == "business_review" {
		analysisCategories := map[string]bool{"customer": false, "product": false, "scenario": false, "inaction": false}
		for factID, key := range factKeys {
			categories := []string{}
			for category, matched := range map[string]bool{
				"customer": strings.Contains(key, "customer") || strings.Contains(key, "客户") || strings.Contains(key, "segment") || strings.Contains(key, "客群"),
				"product":  strings.Contains(key, "product") || strings.Contains(key, "产品") || strings.Contains(key, "portfolio") || strings.Contains(key, "sku"),
				"scenario": strings.Contains(key, "scenario") || strings.Contains(key, "情景") || strings.Contains(key, "forecast") || strings.Contains(key, "预测"),
				"inaction": strings.Contains(key, "inaction") || strings.Contains(key, "不行动") || strings.Contains(key, "cost_of_delay") || strings.Contains(key, "延误"),
			} {
				if matched {
					categories = append(categories, category)
					analysisCategories[category] = true
				}
			}
			isDecisionAnalysis := len(categories) > 0
			if isDecisionAnalysis && !represented[factID] {
				issues = append(issues, officeProjectIssue{
					Code:    "quality.communication_decision_analysis_omitted",
					Message: fmt.Sprintf("source-backed management analysis fact %s was omitted from the shared content plan", factID),
				})
			}
		}
		missingCategories := []string{}
		for _, category := range []string{"customer", "product", "scenario", "inaction"} {
			if !analysisCategories[category] {
				missingCategories = append(missingCategories, category)
			}
		}
		if len(missingCategories) > 0 {
			issues = append(issues, officeProjectIssue{
				Code:    "confirmation.decision_analysis_evidence_missing",
				Message: fmt.Sprintf("business review source material does not substantiate %s analysis; request evidence or mark the section unavailable instead of inventing it", strings.Join(missingCategories, ", ")),
			})
		}
	}
	return issues
}

func buildContentVisualAssessment(project officeProject) result {
	if project.ContentVisualPlan == nil {
		return result{"configured": false}
	}
	blocksByFormat := map[string]int{}
	layoutIntents := map[string]result{}
	slideClaimsByDeliverable := map[string]int{}
	totalBlocks := 0
	factBearingBlocks := 0
	evidenceClosedBlocks := 0
	evidenceClosedFactBindings := 0
	evidenceByDeliverableFactRepresentation := map[string]bool{}
	for _, binding := range project.EvidenceChain {
		evidenceByDeliverableFactRepresentation[binding.DeliverableID+"\x00"+binding.FactID+"\x00"+binding.Representation] = true
	}
	for _, layout := range project.ContentVisualPlan.Layouts {
		blocksByFormat[layout.Format] += len(layout.Blocks)
		slideClaimsByDeliverable[layout.DeliverableID] = len(layout.Slides)
		layoutIntents[layout.DeliverableID] = result{
			"readingFlow":         layout.LayoutIntent.ReadingFlow,
			"hierarchy":           layout.LayoutIntent.Hierarchy,
			"constraintRefs":      layout.LayoutIntent.ConstraintRefs,
			"adaptationRuleCount": len(layout.LayoutIntent.AdaptationRules),
		}
		totalBlocks += len(layout.Blocks)
		for _, block := range layout.Blocks {
			if len(block.FactRefs) == 0 {
				continue
			}
			factBearingBlocks++
			closed := true
			for _, factID := range block.FactRefs {
				if contentVisualBlockHasEvidence(evidenceByDeliverableFactRepresentation, layout.DeliverableID, factID, block.Kind) {
					evidenceClosedFactBindings++
				} else {
					closed = false
				}
			}
			if closed {
				evidenceClosedBlocks++
			}
		}
	}
	return result{
		"configured":                 true,
		"schemaVersion":              project.ContentVisualPlan.SchemaVersion,
		"planId":                     project.ContentVisualPlan.PlanID,
		"narrativeSections":          len(project.ContentVisualPlan.Narrative),
		"editableLayouts":            len(project.ContentVisualPlan.Layouts),
		"layoutBlocks":               totalBlocks,
		"factBearingBlocks":          factBearingBlocks,
		"evidenceClosedBlocks":       evidenceClosedBlocks,
		"evidenceClosedFactBindings": evidenceClosedFactBindings,
		"readbackEvidenceClosed":     evidenceClosedBlocks == factBearingBlocks,
		"blocksByFormat":             blocksByFormat,
		"adaptiveLayoutIntents":      layoutIntents,
		"slideClaimsByDeliverable":   slideClaimsByDeliverable,
		"businessColorSemantics":     project.ContentVisualPlan.SemanticColors != nil,
		"candidateStrategy":          project.ContentVisualPlan.RefinementPolicy.CandidateStrategy,
		"maximumRepairPasses":        project.ContentVisualPlan.RefinementPolicy.MaxPasses,
	}
}

type officeLivingDocument struct {
	SchemaVersion  int                       `json:"schemaVersion"`
	LineageID      string                    `json:"lineageId"`
	ParentRevision string                    `json:"parentRevision,omitempty"`
	UpdateMode     string                    `json:"updateMode"`
	Dependencies   []officeProjectDependency `json:"dependencies"`
}

type officeProjectDependency struct {
	DependencyID string `json:"dependencyId"`
	FromType     string `json:"fromType"`
	FromID       string `json:"fromId"`
	ToType       string `json:"toType"`
	ToID         string `json:"toId"`
}

type officeCLIIssue struct {
	ID         string `json:"id"`
	Type       any    `json:"type"`
	Subtype    string `json:"subtype"`
	Severity   any    `json:"severity"`
	Path       string `json:"path"`
	Message    string `json:"message"`
	Context    string `json:"context,omitempty"`
	Suggestion string `json:"suggestion,omitempty"`
}

type officeCLIIssuesEnvelope struct {
	Success bool `json:"success"`
	Data    struct {
		Count  int              `json:"count"`
		Issues []officeCLIIssue `json:"issues"`
	} `json:"data"`
}

func validateOfficeProjectExtensions(
	project officeProject,
	sourceIDs map[string]bool,
	factIDs map[string]bool,
	deliverables map[string]officeProjectDeliverable,
	diagramIDs map[string]bool,
	communicationChoices map[string]officeRepresentationChoice,
) error {
	if (project.QualityPolicy != nil || len(project.EvidenceChain) != 0) && (project.Goal.QualityEngineVersion == nil || *project.Goal.QualityEngineVersion != 1) {
		return errors.New("OfficeProject quality extensions require qualityEngineVersion 1")
	}
	if project.Goal.ForceSmartDelivery && project.QualityPolicy != nil && project.CommunicationIntent == nil {
		return errors.New("smart delivery quality acceptance requires CommunicationIntent")
	}
	if project.LivingDocument != nil && (project.Goal.LivingDocumentVersion == nil || *project.Goal.LivingDocumentVersion != 1) {
		return errors.New("OfficeProject livingDocument requires livingDocumentVersion 1")
	}
	if project.EnterpriseMemory != nil && (project.Goal.EnterpriseMemoryVersion == nil || *project.Goal.EnterpriseMemoryVersion != 1) {
		return errors.New("OfficeProject enterpriseMemory requires enterpriseMemoryVersion 1")
	}
	if project.MaterialBundle != nil && (project.Goal.MaterialBundleVersion == nil || *project.Goal.MaterialBundleVersion != 1) {
		return errors.New("OfficeProject materialBundle requires materialBundleVersion 1")
	}
	if project.ContentVisualPlan != nil && (project.Goal.ContentVisualEngineVersion == nil || *project.Goal.ContentVisualEngineVersion != 1) {
		return errors.New("OfficeProject contentVisualPlan requires contentVisualEngineVersion 1")
	}
	if len(project.VisualAssets) > 0 && (project.Goal.VisualAssetEngineVersion == nil || *project.Goal.VisualAssetEngineVersion != 1) {
		return errors.New("OfficeProject visualAssets require visualAssetEngineVersion 1")
	}
	if len(project.VisualAssets) > 0 && project.Goal.ProjectPhase == "delivery" && (project.Goal.ContentVisualEngineVersion == nil || *project.Goal.ContentVisualEngineVersion != 1) {
		return errors.New("OfficeProject delivery visualAssets require contentVisualEngineVersion 1")
	}
	if project.Goal.VisualAssetEngineVersion != nil && *project.Goal.VisualAssetEngineVersion == 1 && len(project.VisualAssets) == 0 {
		return errors.New("visualAssetEngineVersion 1 requires visualAssets")
	}
	if project.Goal.ContentVisualEngineVersion != nil && *project.Goal.ContentVisualEngineVersion == 1 && project.ContentVisualPlan == nil {
		return errors.New("contentVisualEngineVersion 1 requires contentVisualPlan")
	}
	if project.Goal.AdaptiveCompositionVersion != nil && *project.Goal.AdaptiveCompositionVersion == 1 && (project.Goal.ContentVisualEngineVersion == nil || *project.Goal.ContentVisualEngineVersion != 1) {
		return errors.New("adaptiveCompositionVersion 1 requires contentVisualEngineVersion 1")
	}
	if project.Goal.ContentVisualEngineVersion != nil && *project.Goal.ContentVisualEngineVersion == 1 && (project.CommunicationIntent == nil || project.CommunicationIntent.VisualDirection == nil) {
		return errors.New("contentVisualEngineVersion 1 requires CommunicationIntent visualDirection")
	}
	if project.Goal.MaterialBundleVersion != nil && *project.Goal.MaterialBundleVersion == 1 && project.MaterialBundle == nil {
		return errors.New("materialBundleVersion 1 requires materialBundle")
	}
	if project.MaterialBundle != nil {
		if err := validateMaterialBundle(project.MaterialBundle, project.Sources, sourceIDs); err != nil {
			return err
		}
	}
	if err := validateVisualAssets(project.VisualAssets, sourceIDs); err != nil {
		return err
	}
	if memory := project.EnterpriseMemory; memory != nil {
		if memory.SchemaVersion != 1 || !officeProjectIDPattern.MatchString(memory.MemoryID) || strings.TrimSpace(memory.Version) == "" || strings.TrimSpace(memory.Definition) == "" || !sha256Pattern.MatchString(memory.SHA256) || len(memory.SourceRefs) == 0 {
			return errors.New("OfficeProject enterpriseMemory binding is incomplete")
		}
		seen := map[string]bool{}
		for _, sourceID := range memory.SourceRefs {
			if !sourceIDs[sourceID] || seen[sourceID] {
				return errors.New("OfficeProject enterpriseMemory has an invalid or duplicate sourceRef")
			}
			seen[sourceID] = true
		}
	}

	evidenceIDs := map[string]bool{}
	evidenceByFact := map[string]bool{}
	evidenceByChoiceFact := map[string]bool{}
	for _, binding := range project.EvidenceChain {
		if !officeProjectIDPattern.MatchString(binding.EvidenceID) || evidenceIDs[binding.EvidenceID] || !factIDs[binding.FactID] || deliverables[binding.DeliverableID].DeliverableID == "" || strings.TrimSpace(binding.Purpose) == "" {
			return fmt.Errorf("invalid or duplicate evidence binding: %s", binding.EvidenceID)
		}
		evidenceIDs[binding.EvidenceID] = true
		evidenceByFact[binding.FactID] = true
		if binding.RepresentationChoiceID != "" {
			evidenceByChoiceFact[binding.RepresentationChoiceID+"\x00"+binding.FactID] = true
		}
		if _, err := consistencyValuesEqual(binding.Kind, json.RawMessage(`"x"`), json.RawMessage(`"x"`)); err != nil && binding.Kind != "numeric" && binding.Kind != "percentage" && binding.Kind != "currency" {
			return fmt.Errorf("evidence binding %s: %w", binding.EvidenceID, err)
		}
		expectedChoiceRepresentation := binding.Representation
		if expectedChoiceRepresentation == "claim" {
			expectedChoiceRepresentation = "body"
		}
		if binding.Representation != "claim" && binding.Representation != "table" && binding.Representation != "chart" && binding.Representation != "diagram" {
			return fmt.Errorf("evidence binding %s has an invalid representation", binding.EvidenceID)
		}
		if project.CommunicationIntent != nil {
			choice, ok := communicationChoices[binding.RepresentationChoiceID]
			if !ok || choice.Representation != expectedChoiceRepresentation || !containsString(choice.FactRefs, binding.FactID) || !containsString(choice.TargetFormats, deliverables[binding.DeliverableID].Format) {
				return fmt.Errorf("evidence binding %s is not closed over CommunicationIntent", binding.EvidenceID)
			}
		} else if binding.RepresentationChoiceID != "" {
			return fmt.Errorf("evidence binding %s references CommunicationIntent on a legacy project", binding.EvidenceID)
		}
		if binding.Representation == "diagram" {
			if !diagramIDs[binding.DiagramID] || binding.Pattern != "" || binding.ObjectPath != "" {
				return fmt.Errorf("evidence binding %s has an invalid DiagramSpec binding", binding.EvidenceID)
			}
			if !diagramContainsProjectFact(project, binding.DiagramID, binding.FactID, binding.DeliverableID) {
				return fmt.Errorf("evidence binding %s is not present in the target DiagramSpec", binding.EvidenceID)
			}
		} else {
			if strings.TrimSpace(binding.Pattern) == "" || binding.DiagramID != "" {
				return fmt.Errorf("evidence binding %s requires one visible readback pattern", binding.EvidenceID)
			}
			compiled, err := regexp.Compile(binding.Pattern)
			if err != nil || compiled.NumSubexp() > 1 {
				return fmt.Errorf("evidence binding %s pattern must be RE2-compatible with at most one capture group", binding.EvidenceID)
			}
			if binding.Representation == "chart" && strings.TrimSpace(binding.ObjectPath) == "" {
				return fmt.Errorf("chart evidence binding %s requires objectPath", binding.EvidenceID)
			}
			if binding.Representation == "chart" && (binding.SourceRef != "" || binding.SeriesIndex != nil || binding.ValueIndex != nil || binding.FormulaPath != "") {
				if !sourceIDs[binding.SourceRef] || strings.TrimSpace(binding.SourceObjectPath) == "" || binding.SourceScale <= 0 || binding.SeriesIndex == nil || *binding.SeriesIndex < 0 || binding.ValueIndex == nil || *binding.ValueIndex < 0 || strings.TrimSpace(binding.Category) == "" || strings.TrimSpace(binding.FormulaPath) == "" || strings.TrimSpace(binding.FormulaPattern) == "" {
					return fmt.Errorf("chart evidence binding %s has an incomplete data-conclusion-chart trace", binding.EvidenceID)
				}
				if _, err := regexp.Compile(binding.FormulaPattern); err != nil {
					return fmt.Errorf("chart evidence binding %s formulaPattern is invalid", binding.EvidenceID)
				}
			}
			if binding.Representation != "chart" && binding.ObjectPath != "" {
				return fmt.Errorf("only chart evidence may declare objectPath: %s", binding.EvidenceID)
			}
		}
	}
	if project.ContentVisualPlan != nil {
		if err := validateContentVisualPlan(project, communicationChoices); err != nil {
			return err
		}
	}
	if project.QualityPolicy != nil {
		policy := project.QualityPolicy
		validSeverity := map[string]bool{"error": true, "warning": true, "info": true}
		for _, severity := range policy.BlockSeverities {
			if !validSeverity[strings.ToLower(severity)] {
				return fmt.Errorf("qualityPolicy block severity is invalid: %s", severity)
			}
		}
		for _, subtype := range policy.BlockSubtypes {
			if !regexp.MustCompile(`^[a-z][a-z0-9_]{0,79}$`).MatchString(subtype) {
				return fmt.Errorf("qualityPolicy block subtype is invalid: %s", subtype)
			}
		}
		seenPhrases := map[string]bool{}
		for _, phrase := range policy.ForbiddenOutputPhrases {
			normalized := strings.TrimSpace(phrase)
			if len([]rune(normalized)) < 3 || len([]rune(normalized)) > 120 || seenPhrases[normalized] {
				return errors.New("qualityPolicy forbiddenOutputPhrases contains an invalid or duplicate phrase")
			}
			seenPhrases[normalized] = true
		}
		if policy.EvidenceTraceability {
			if len(project.EvidenceChain) == 0 {
				return errors.New("qualityPolicy requires a non-empty evidenceChain")
			}
			if project.CommunicationIntent != nil {
				for _, factID := range project.CommunicationIntent.InformationPriority.Core {
					if !evidenceByFact[factID] {
						return fmt.Errorf("core fact has no visible evidence binding: %s", factID)
					}
				}
			}
		}
		if policy.CompleteCoreChoiceEvidence {
			if project.CommunicationIntent == nil {
				return errors.New("completeCoreChoiceEvidence requires CommunicationIntent")
			}
			coreFacts := map[string]bool{}
			for _, factID := range project.CommunicationIntent.InformationPriority.Core {
				coreFacts[factID] = true
			}
			for _, choice := range project.CommunicationIntent.RepresentationChoices {
				if choice.InformationTier != "core" {
					continue
				}
				for _, factID := range choice.FactRefs {
					if coreFacts[factID] && !evidenceByChoiceFact[choice.ChoiceID+"\x00"+factID] {
						return fmt.Errorf("core representation choice %s has no evidence binding for fact %s", choice.ChoiceID, factID)
					}
				}
			}
		}
		if policy.FidelityPreservation && project.Goal.ModifyExisting {
			for _, item := range project.Deliverables {
				if item.Format != "pdf" && item.BaselineSourceID == "" {
					return fmt.Errorf("fidelityPreservation requires baseline editing for %s", item.DeliverableID)
				}
			}
		}
		if policy.LivingDocumentImpact && project.LivingDocument == nil {
			return errors.New("qualityPolicy requires a livingDocument impact contract")
		}
	}
	if project.LivingDocument != nil {
		if err := validateLivingDocument(project, sourceIDs, factIDs, deliverables, diagramIDs); err != nil {
			return err
		}
	}
	return nil
}

func validateVisualAssets(assets []officeVisualAsset, sourceIDs map[string]bool) error {
	validMediaKinds := map[string]bool{"raster": true, "vector": true, "rendered_page": true}
	validRoles := map[string]bool{
		"logo": true, "product": true, "team": true, "screenshot": true,
		"case_photo": true, "icon": true, "evidence": true, "decorative": true, "unknown": true,
	}
	validAssetClasses := map[string]bool{
		"brand_asset": true, "business_media": true, "historical_screenshot": true,
		"evidence": true, "decorative": true, "unclassified": true,
	}
	validStatuses := map[string]bool{"candidate": true, "approved": true, "rejected": true}
	validOrientations := map[string]bool{"landscape": true, "portrait": true, "square": true, "unknown": true}
	validBackgrounds := map[string]bool{"": true, "light": true, "dark": true, "mixed": true, "transparent": true, "unknown": true}
	validSubjects := map[string]bool{"": true, "logo": true, "product": true, "person": true, "interface": true, "scene": true, "diagram": true, "unknown": true}
	validOperations := map[string]bool{
		"trim_border": true, "crop_to_focal_point": true, "remove_outer_whitespace": true,
		"remove_window_frame": true, "harmonize_color_temperature": true,
		"background_cutout": true, "background_unify": true, "generate_crop_variants": true,
		"select_background_contrast_variant": true,
	}
	validVariantPurposes := map[string]bool{"layout_crop": true, "subject_cutout": true, "light_background": true, "dark_background": true}
	seenIDs := map[string]bool{}
	seenHashes := map[string]bool{}
	for _, asset := range assets {
		if !officeProjectIDPattern.MatchString(asset.AssetID) || seenIDs[asset.AssetID] || !sourceIDs[asset.SourceRef] || strings.TrimSpace(asset.Path) == "" || !sha256Pattern.MatchString(asset.SHA256) || seenHashes[asset.SHA256] || !validMediaKinds[asset.MediaKind] || !validRoles[asset.Role] || !validAssetClasses[asset.AssetClass] || !validStatuses[asset.ApprovalStatus] || strings.TrimSpace(asset.SourceLocator) == "" || !validOrientations[asset.Orientation] || !validBackgrounds[asset.Background] || !validSubjects[asset.Subject] {
			return fmt.Errorf("invalid or duplicate visual asset: %s", asset.AssetID)
		}
		if (asset.PixelWidth == nil) != (asset.PixelHeight == nil) || (asset.PixelWidth != nil && (*asset.PixelWidth < 1 || *asset.PixelHeight < 1)) {
			return fmt.Errorf("visual asset %s has incomplete dimensions", asset.AssetID)
		}
		if (asset.NormalizedPixelWidth == nil) != (asset.NormalizedPixelHeight == nil) || (asset.NormalizedPixelWidth != nil && (*asset.NormalizedPixelWidth < 1 || *asset.NormalizedPixelHeight < 1)) {
			return fmt.Errorf("visual asset %s has incomplete normalized dimensions", asset.AssetID)
		}
		if (asset.NormalizedPath == "") != (asset.NormalizedSHA256 == "") || (asset.NormalizedSHA256 != "" && !sha256Pattern.MatchString(asset.NormalizedSHA256)) {
			return fmt.Errorf("visual asset %s has an incomplete normalized copy", asset.AssetID)
		}
		seenOccurrences := map[string]bool{}
		canonicalOccurrence := asset.SourceRef + "\x00" + asset.SourceLocator
		for _, occurrence := range asset.Occurrences {
			key := occurrence.SourceRef + "\x00" + occurrence.SourceLocator
			if !sourceIDs[occurrence.SourceRef] || strings.TrimSpace(occurrence.SourceLocator) == "" || seenOccurrences[key] {
				return fmt.Errorf("visual asset %s has an invalid or duplicate occurrence", asset.AssetID)
			}
			seenOccurrences[key] = true
			if occurrence.Page != nil && *occurrence.Page < 1 {
				return fmt.Errorf("visual asset %s has an invalid occurrence page", asset.AssetID)
			}
			if len([]rune(occurrence.Caption)) > 300 || len([]rune(occurrence.NearbyText)) > 1200 || len([]rune(occurrence.Element)) > 120 {
				return fmt.Errorf("visual asset %s has oversized occurrence context", asset.AssetID)
			}
		}
		if len(asset.Occurrences) > 0 && !seenOccurrences[canonicalOccurrence] {
			return fmt.Errorf("visual asset %s occurrences omit the canonical source location", asset.AssetID)
		}
		if point := asset.FocalPoint; point != nil && (point.X < 0 || point.X > 1 || point.Y < 0 || point.Y > 1 || point.Confidence < 0 || point.Confidence > 1) {
			return fmt.Errorf("visual asset %s has an invalid focal point", asset.AssetID)
		}
		for _, region := range asset.TextSafeRegions {
			if region.X < 0 || region.Y < 0 || region.Width <= 0 || region.Height <= 0 || region.X+region.Width > 1 || region.Y+region.Height > 1 || region.Confidence < 0 || region.Confidence > 1 {
				return fmt.Errorf("visual asset %s has an invalid text-safe region", asset.AssetID)
			}
		}
		seenOperations := map[string]bool{}
		for _, operation := range asset.Operations {
			if !validOperations[operation] || seenOperations[operation] {
				return fmt.Errorf("visual asset %s has an invalid normalization operation", asset.AssetID)
			}
			seenOperations[operation] = true
		}
		variantIDs := map[string]bool{}
		variantHashes := map[string]bool{}
		for _, variant := range asset.Variants {
			if !officeProjectIDPattern.MatchString(variant.VariantID) || variantIDs[variant.VariantID] || strings.TrimSpace(variant.Path) == "" || !sha256Pattern.MatchString(variant.SHA256) || variantHashes[variant.SHA256] || !validVariantPurposes[variant.Purpose] || variant.PixelWidth < 1 || variant.PixelHeight < 1 || !validBackgrounds[variant.Background] {
				return fmt.Errorf("visual asset %s has an invalid or duplicate variant", asset.AssetID)
			}
			variantIDs[variant.VariantID] = true
			variantHashes[variant.SHA256] = true
			seenVariantOperations := map[string]bool{}
			for _, operation := range variant.Operations {
				if !validOperations[operation] || seenVariantOperations[operation] {
					return fmt.Errorf("visual asset %s variant %s has an invalid operation", asset.AssetID, variant.VariantID)
				}
				seenVariantOperations[operation] = true
			}
		}
		for _, preferred := range []string{asset.PreferredOnLight, asset.PreferredOnDark} {
			if preferred != "" && !variantIDs[preferred] {
				return fmt.Errorf("visual asset %s references an unavailable preferred variant", asset.AssetID)
			}
		}
		if quality := asset.Quality; quality != nil {
			if quality.SharpnessScore < 0 || quality.SharpnessScore > 2 || quality.MinimumRecommendedWidth < 1 || quality.MinimumRecommendedHeight < 1 {
				return fmt.Errorf("visual asset %s has invalid quality diagnostics", asset.AssetID)
			}
			seenRisks := map[string]bool{}
			for _, risk := range quality.RiskCodes {
				if !map[string]bool{"low_resolution": true, "low_sharpness": true, "background_cutout_unavailable": true}[risk] || seenRisks[risk] {
					return fmt.Errorf("visual asset %s has an invalid quality risk", asset.AssetID)
				}
				seenRisks[risk] = true
			}
		}
		seenIDs[asset.AssetID] = true
		seenHashes[asset.SHA256] = true
	}
	return nil
}

func validateMaterialBundle(bundle *officeMaterialBundle, sources []officeProjectSource, sourceIDs map[string]bool) error {
	if bundle.SchemaVersion != 1 || !officeProjectIDPattern.MatchString(bundle.BundleID) || len(bundle.Items) == 0 {
		return errors.New("OfficeProject materialBundle identity is incomplete")
	}
	validKinds := map[string]bool{
		"office": true, "spreadsheet": true, "pdf": true, "scan": true,
		"image": true, "web": true, "email": true, "structured_data": true,
		"database_export": true, "erp_export": true, "crm_export": true,
		"archive": true, "text": true, "other": true,
	}
	validRoles := map[string]bool{
		"baseline": true, "data": true, "template": true, "brand_reference": true,
		"evidence": true, "historical": true, "material": true,
	}
	validExtracted := map[string]bool{
		"text": true, "table": true, "image": true, "ocr": true,
		"metadata": true, "office_structure": true, "formula": true,
		"chart": true, "notes": true, "web_content": true, "email_headers": true,
	}
	materialIDs := map[string]bool{}
	coveredSources := map[string]bool{}
	sourceByID := map[string]officeProjectSource{}
	for _, source := range sources {
		sourceByID[source.SourceID] = source
	}
	for _, item := range bundle.Items {
		if !officeProjectIDPattern.MatchString(item.MaterialID) || materialIDs[item.MaterialID] || !sourceIDs[item.SourceRef] || coveredSources[item.SourceRef] || !validKinds[item.Kind] || !validRoles[item.Role] || item.Confidence < 0 || item.Confidence > 1 || len(item.ExtractedKinds) == 0 {
			return fmt.Errorf("invalid materialBundle item: %s", item.MaterialID)
		}
		materialIDs[item.MaterialID] = true
		coveredSources[item.SourceRef] = true
		seenKinds := map[string]bool{}
		for _, kind := range item.ExtractedKinds {
			if !validExtracted[kind] || seenKinds[kind] {
				return fmt.Errorf("materialBundle item %s has invalid extractedKinds", item.MaterialID)
			}
			seenKinds[kind] = true
		}
		source := sourceByID[item.SourceRef]
		claimsReadableText := seenKinds["text"] || seenKinds["ocr"] || seenKinds["web_content"] || seenKinds["email_headers"] || seenKinds["notes"]
		if claimsReadableText && len(source.Sections) == 0 && strings.TrimSpace(source.MarkdownPath) == "" {
			return fmt.Errorf("materialBundle item %s claims readable text without a source summary", item.MaterialID)
		}
		if seenKinds["table"] && len(source.Tables) == 0 && strings.TrimSpace(source.MarkdownPath) == "" {
			return fmt.Errorf("materialBundle item %s claims a table without a table summary", item.MaterialID)
		}
	}
	if len(coveredSources) != len(sourceIDs) {
		return errors.New("materialBundle must cover every OfficeProject source exactly once")
	}
	validRelations := map[string]bool{"previous_version": true, "supplements": true, "template_for": true, "attachment_of": true, "derived_from": true}
	relationIDs := map[string]bool{}
	for _, relation := range bundle.Relations {
		if !officeProjectIDPattern.MatchString(relation.RelationID) || relationIDs[relation.RelationID] || relation.FromID == relation.ToID || !materialIDs[relation.FromID] || !materialIDs[relation.ToID] || !validRelations[relation.Kind] {
			return fmt.Errorf("invalid materialBundle relation: %s", relation.RelationID)
		}
		relationIDs[relation.RelationID] = true
	}
	return nil
}

func validateContentVisualPlan(project officeProject, choices map[string]officeRepresentationChoice) error {
	plan := project.ContentVisualPlan
	if plan.SchemaVersion != 1 || !officeProjectIDPattern.MatchString(plan.PlanID) || project.CommunicationIntent == nil || project.CommunicationIntent.VisualDirection == nil || project.Goal.QualityEngineVersion == nil || *project.Goal.QualityEngineVersion != 1 || len(plan.Narrative) == 0 || len(plan.Layouts) == 0 {
		return errors.New("OfficeProject contentVisualPlan identity is incomplete")
	}
	factIDs := map[string]bool{}
	for _, fact := range project.Facts {
		factIDs[fact.FactID] = true
	}
	sectionIDs := map[string]bool{}
	choiceCoverage := map[string]bool{}
	orders := map[int]bool{}
	for _, section := range plan.Narrative {
		if !officeProjectIDPattern.MatchString(section.SectionID) || sectionIDs[section.SectionID] || strings.TrimSpace(section.Role) == "" || strings.TrimSpace(section.Headline) == "" || strings.TrimSpace(section.Purpose) == "" || section.Order < 1 || orders[section.Order] || len(section.RepresentationChoiceRefs) == 0 {
			return fmt.Errorf("invalid contentVisualPlan narrative section: %s", section.SectionID)
		}
		sectionIDs[section.SectionID] = true
		orders[section.Order] = true
		sectionFacts := map[string]bool{}
		for _, factID := range section.FactRefs {
			if !factIDs[factID] || sectionFacts[factID] {
				return fmt.Errorf("contentVisualPlan section %s has invalid factRefs", section.SectionID)
			}
			sectionFacts[factID] = true
		}
		for _, choiceID := range section.RepresentationChoiceRefs {
			choice, ok := choices[choiceID]
			if !ok || choiceCoverage[choiceID] {
				return fmt.Errorf("contentVisualPlan section %s has invalid representationChoiceRefs", section.SectionID)
			}
			for _, factID := range choice.FactRefs {
				if !sectionFacts[factID] {
					return fmt.Errorf("contentVisualPlan section %s does not cover its representation facts", section.SectionID)
				}
			}
			choiceCoverage[choiceID] = true
		}
	}
	if len(choiceCoverage) != len(choices) {
		return errors.New("contentVisualPlan must place every CommunicationIntent representation choice exactly once")
	}
	deliverables := map[string]officeProjectDeliverable{}
	for _, deliverable := range project.Deliverables {
		deliverables[deliverable.DeliverableID] = deliverable
	}
	validBlockKinds := map[string]bool{"title": true, "narrative": true, "kpi": true, "table": true, "chart": true, "diagram": true, "callout": true, "image": true, "action": true, "appendix": true}
	validVisualForms := map[string]bool{
		"auto": true, "headline": true, "narrative": true, "kpi": true,
		"trend": true, "threshold": true, "product": true, "case": true, "comparison": true, "composition": true,
		"risk_matrix": true, "timeline": true, "responsibility_matrix": true,
		"decision_contract": true, "detail_table": true, "diagram": true, "image": true,
	}
	validImportance := map[string]bool{"primary": true, "supporting": true, "context": true}
	validColorRoles := map[string]bool{"primary": true, "positive": true, "warning": true, "risk": true, "neutral": true}
	paidGrade := project.QualityPolicy != nil && project.QualityPolicy.RequirePaidGradeVisuals
	visualAssetMode := project.Goal.VisualAssetEngineVersion != nil && *project.Goal.VisualAssetEngineVersion == 1
	adaptiveCompositionMode := project.Goal.AdaptiveCompositionVersion != nil && *project.Goal.AdaptiveCompositionVersion == 1
	visualAssets := map[string]officeVisualAsset{}
	for _, asset := range project.VisualAssets {
		visualAssets[asset.AssetID] = asset
	}
	requiredCompositionDrivers := map[string]bool{"subject_focus": true, "text_safe_area": true, "reading_order": true, "density_budget": true, "brand_profile": true}
	usedVisualAssets := map[string]bool{}
	if paidGrade {
		colors := plan.SemanticColors
		if colors == nil || strings.TrimSpace(colors.Primary) == "" || strings.TrimSpace(colors.Positive) == "" || strings.TrimSpace(colors.Warning) == "" || strings.TrimSpace(colors.Risk) == "" || strings.TrimSpace(colors.Neutral) == "" {
			return errors.New("contentVisualPlan paid-grade visuals require complete business color semantics")
		}
	}
	visualConstraints := map[string]officeVisualConstraint{}
	requiredConstraintsByFormat := map[string]map[string]bool{"docx": {}, "xlsx": {}, "pptx": {}}
	for _, constraint := range project.CommunicationIntent.VisualDirection.Constraints {
		visualConstraints[constraint.ConstraintID] = constraint
		if constraint.Priority == "required" {
			for _, format := range constraint.TargetFormats {
				if requiredConstraintsByFormat[format] != nil {
					requiredConstraintsByFormat[format][constraint.ConstraintID] = true
				}
			}
		}
	}
	layoutIDs := map[string]bool{}
	blockIDs := map[string]bool{}
	sectionPlacement := map[string]bool{}
	evidenceByDeliverableFactRepresentation := map[string]bool{}
	for _, binding := range project.EvidenceChain {
		evidenceByDeliverableFactRepresentation[binding.DeliverableID+"\x00"+binding.FactID+"\x00"+binding.Representation] = true
	}
	for _, layout := range plan.Layouts {
		deliverable, ok := deliverables[layout.DeliverableID]
		if !ok || deliverable.Format == "pdf" || layoutIDs[layout.DeliverableID] || layout.Format != deliverable.Format || (layout.Density != "concise" && layout.Density != "balanced" && layout.Density != "detailed") || (layout.Overflow != "split" && layout.Overflow != "appendix" && layout.Overflow != "split_then_appendix") || len(layout.Blocks) == 0 {
			return fmt.Errorf("invalid contentVisualPlan layout: %s", layout.DeliverableID)
		}
		intent := layout.LayoutIntent
		if strings.TrimSpace(intent.Rationale) == "" || strings.TrimSpace(intent.ReadingFlow) == "" || strings.TrimSpace(intent.Hierarchy) == "" || strings.TrimSpace(intent.Composition) == "" || len(intent.AdaptationRules) == 0 {
			return fmt.Errorf("contentVisualPlan layout %s has an incomplete adaptive layout intent", layout.DeliverableID)
		}
		seenConstraintRefs := map[string]bool{}
		hasBrandConstraint := false
		for _, constraintID := range intent.ConstraintRefs {
			constraint, found := visualConstraints[constraintID]
			if !found || seenConstraintRefs[constraintID] || !slices.Contains(constraint.TargetFormats, layout.Format) {
				return fmt.Errorf("contentVisualPlan layout %s has an invalid visual constraint binding: %s", layout.DeliverableID, constraintID)
			}
			seenConstraintRefs[constraintID] = true
			if constraint.Source == "brand" {
				hasBrandConstraint = true
			}
		}
		if paidGrade && !hasBrandConstraint {
			return fmt.Errorf("contentVisualPlan layout %s does not bind a source-backed brand constraint", layout.DeliverableID)
		}
		for constraintID := range requiredConstraintsByFormat[layout.Format] {
			if !seenConstraintRefs[constraintID] {
				return fmt.Errorf("contentVisualPlan layout %s omits required visual constraint: %s", layout.DeliverableID, constraintID)
			}
		}
		seenAdaptationRules := map[string]bool{}
		for _, rule := range intent.AdaptationRules {
			if strings.TrimSpace(rule) == "" || seenAdaptationRules[rule] {
				return fmt.Errorf("contentVisualPlan layout %s has an invalid or duplicate adaptation rule", layout.DeliverableID)
			}
			seenAdaptationRules[rule] = true
		}
		if adaptiveCompositionMode {
			seenDrivers := map[string]bool{}
			for _, driver := range intent.CompositionDrivers {
				if !requiredCompositionDrivers[driver] || seenDrivers[driver] {
					return fmt.Errorf("contentVisualPlan layout %s has an invalid composition driver", layout.DeliverableID)
				}
				seenDrivers[driver] = true
			}
			if len(seenDrivers) != len(requiredCompositionDrivers) {
				return fmt.Errorf("contentVisualPlan layout %s omits content-driven composition signals", layout.DeliverableID)
			}
		}
		layoutIDs[layout.DeliverableID] = true
		hasPrimaryBlock := false
		visualForms := map[string]bool{}
		for _, block := range layout.Blocks {
			if !officeProjectIDPattern.MatchString(block.BlockID) || blockIDs[block.BlockID] || !sectionIDs[block.SectionRef] || !validBlockKinds[block.Kind] || strings.TrimSpace(block.LayoutRole) == "" || !validImportance[block.Importance] {
				return fmt.Errorf("invalid contentVisualPlan block: %s", block.BlockID)
			}
			blockIDs[block.BlockID] = true
			if block.VisualForm != "" && !validVisualForms[block.VisualForm] {
				return fmt.Errorf("contentVisualPlan block %s has an invalid visualForm", block.BlockID)
			}
			if block.AllowSparse && (block.Kind != "appendix" || !strings.Contains(strings.ToLower(block.LayoutRole), "appendix") || len(block.AssetRefs) == 0 || block.VisualForm != "image") {
				return fmt.Errorf("contentVisualPlan block %s can exempt density only for an explicit asset-bound image appendix", block.BlockID)
			}
			if block.ColorRole != "" && !validColorRoles[block.ColorRole] {
				return fmt.Errorf("contentVisualPlan block %s has an invalid colorRole", block.BlockID)
			}
			if project.QualityPolicy != nil && project.QualityPolicy.RequireAdaptiveExpression {
				if block.VisualForm == "" || strings.TrimSpace(block.SelectionReason) == "" {
					return fmt.Errorf("contentVisualPlan block %s must record visualForm and selectionReason", block.BlockID)
				}
				if block.Kind != "title" && block.Kind != "appendix" {
					visualForms[block.VisualForm] = true
				}
			}
			if paidGrade && (block.VisualForm == "" || block.VisualForm == "auto" || strings.TrimSpace(block.SelectionReason) == "" || !validColorRoles[block.ColorRole]) {
				return fmt.Errorf("contentVisualPlan block %s must declare an intentional visual form, selection reason and business color role", block.BlockID)
			}
			selectedRoles := map[string]bool{}
			seenAssetRefs := map[string]bool{}
			for _, assetID := range block.AssetRefs {
				asset, found := visualAssets[assetID]
				if !found || asset.ApprovalStatus == "rejected" || seenAssetRefs[assetID] {
					return fmt.Errorf("contentVisualPlan block %s has an invalid visual asset binding", block.BlockID)
				}
				seenAssetRefs[assetID] = true
				usedVisualAssets[assetID] = true
				selectedRoles[asset.Role] = true
			}
			if block.VisualForm == "image" || block.VisualForm == "product" || block.VisualForm == "case" {
				if !visualAssetMode || len(block.AssetRefs) == 0 || strings.TrimSpace(block.AssetPurpose) == "" {
					return fmt.Errorf("contentVisualPlan block %s omits its local visual asset or purpose", block.BlockID)
				}
			}
			if block.VisualForm == "product" && !selectedRoles["product"] {
				return fmt.Errorf("contentVisualPlan product block %s does not use a product visual", block.BlockID)
			}
			if block.VisualForm == "case" && !selectedRoles["case_photo"] && !selectedRoles["screenshot"] && !selectedRoles["evidence"] {
				return fmt.Errorf("contentVisualPlan case block %s does not use source-backed case evidence", block.BlockID)
			}
			sectionPlacement[block.SectionRef] = true
			if block.Importance == "primary" {
				hasPrimaryBlock = true
			}
			sectionFacts := map[string]bool{}
			for _, section := range plan.Narrative {
				if section.SectionID == block.SectionRef {
					for _, factID := range section.FactRefs {
						sectionFacts[factID] = true
					}
					break
				}
			}
			for _, factID := range block.FactRefs {
				if !factIDs[factID] || !sectionFacts[factID] {
					return fmt.Errorf("contentVisualPlan block %s references a fact outside its narrative section", block.BlockID)
				}
				if !contentVisualBlockHasEvidence(evidenceByDeliverableFactRepresentation, layout.DeliverableID, factID, block.Kind) {
					return fmt.Errorf("contentVisualPlan block %s has no matching readback evidence for fact %s in deliverable %s", block.BlockID, factID, layout.DeliverableID)
				}
			}
		}
		if !hasPrimaryBlock {
			return fmt.Errorf("contentVisualPlan layout %s has no primary content block", layout.DeliverableID)
		}
		if project.QualityPolicy != nil && project.QualityPolicy.RequireAdaptiveExpression && len(layout.Blocks) >= 4 && len(visualForms) < 2 {
			return fmt.Errorf("contentVisualPlan layout %s repeats one visual form instead of adapting expression to the content", layout.DeliverableID)
		}
		if paidGrade && layout.Format == "pptx" {
			if err := validatePaidGradePresentationSlides(layout, factIDs, evidenceByDeliverableFactRepresentation, validVisualForms, validColorRoles, visualAssets, visualAssetMode); err != nil {
				return err
			}
		} else if len(layout.Slides) > 0 {
			return fmt.Errorf("contentVisualPlan layout %s may only declare slides for pptx", layout.DeliverableID)
		}
	}
	if visualAssetMode && len(usedVisualAssets) == 0 {
		return errors.New("contentVisualPlan does not reuse any supplied local visual asset")
	}
	for _, deliverable := range project.Deliverables {
		if deliverable.Format != "pdf" && !layoutIDs[deliverable.DeliverableID] {
			return fmt.Errorf("contentVisualPlan omits editable deliverable layout: %s", deliverable.DeliverableID)
		}
	}
	for sectionID := range sectionIDs {
		if !sectionPlacement[sectionID] {
			return fmt.Errorf("contentVisualPlan narrative section is not placed: %s", sectionID)
		}
	}
	policy := plan.RefinementPolicy
	if policy.MaxPasses < 1 || policy.MaxPasses > 3 || policy.CandidateStrategy != "score_then_select" {
		return errors.New("contentVisualPlan refinementPolicy is invalid")
	}
	requiredDimensions := map[string]bool{"structure": true, "visual": true, "facts": true, "expression": true, "editability": true}
	seenDimensions := map[string]bool{}
	for _, dimension := range policy.MandatoryDimensions {
		if !requiredDimensions[dimension] || seenDimensions[dimension] {
			return errors.New("contentVisualPlan refinementPolicy has invalid mandatoryDimensions")
		}
		seenDimensions[dimension] = true
	}
	if len(seenDimensions) != len(requiredDimensions) {
		return errors.New("contentVisualPlan refinementPolicy must require all delivery quality dimensions")
	}
	validRepairs := map[string]bool{"reflow_text": true, "split_overflow": true, "fit_table": true, "relayout_chart": true, "relayout_visual": true, "contrast_theme": true, "move_appendix": true}
	seenRepairs := map[string]bool{}
	for _, repair := range policy.DeterministicRepairs {
		if !validRepairs[repair] || seenRepairs[repair] {
			return errors.New("contentVisualPlan refinementPolicy has invalid deterministicRepairs")
		}
		seenRepairs[repair] = true
	}
	return nil
}

func validatePaidGradePresentationSlides(layout officeDeliverableLayout, factIDs map[string]bool, evidence map[string]bool, validVisualForms, validColorRoles map[string]bool, visualAssets map[string]officeVisualAsset, visualAssetMode bool) error {
	if len(layout.Slides) == 0 {
		return fmt.Errorf("contentVisualPlan presentation %s has no slide-level business claims", layout.DeliverableID)
	}
	validRoles := map[string]bool{"cover": true, "decision": true, "evidence": true, "comparison": true, "risk": true, "action": true, "diagram": true, "appendix": true}
	validHierarchy := map[string]bool{"conclusion": true, "evidence": true, "action": true, "source": true}
	seenNumbers := map[int]bool{}
	seenConclusions := map[string]bool{}
	forms := map[string]bool{}
	for _, slide := range layout.Slides {
		conclusion := strings.TrimSpace(slide.Conclusion)
		normalizedConclusion := normalizeSemanticText(conclusion)
		if slide.SlideNumber < 1 || slide.SlideNumber > 256 || seenNumbers[slide.SlideNumber] || !validRoles[slide.Role] || conclusion == "" || len([]rune(conclusion)) > 240 || seenConclusions[normalizedConclusion] || !validVisualForms[slide.VisualForm] || slide.VisualForm == "auto" || !validColorRoles[slide.ColorRole] {
			return fmt.Errorf("contentVisualPlan presentation %s has an invalid slide claim at slide %d", layout.DeliverableID, slide.SlideNumber)
		}
		seenNumbers[slide.SlideNumber] = true
		seenConclusions[normalizedConclusion] = true
		forms[slide.VisualForm] = true
		seenHierarchy := map[string]bool{}
		for _, level := range slide.Hierarchy {
			if !validHierarchy[level] || seenHierarchy[level] {
				return fmt.Errorf("contentVisualPlan presentation %s slide %d has an invalid hierarchy", layout.DeliverableID, slide.SlideNumber)
			}
			seenHierarchy[level] = true
		}
		if !seenHierarchy["conclusion"] || (slide.Role != "cover" && !seenHierarchy["evidence"]) {
			return fmt.Errorf("contentVisualPlan presentation %s slide %d omits conclusion/evidence hierarchy", layout.DeliverableID, slide.SlideNumber)
		}
		if slide.Role != "cover" && len(slide.FactRefs) == 0 {
			return fmt.Errorf("contentVisualPlan presentation %s slide %d has no supporting facts", layout.DeliverableID, slide.SlideNumber)
		}
		seenFacts := map[string]bool{}
		for _, factID := range slide.FactRefs {
			if !factIDs[factID] || seenFacts[factID] {
				return fmt.Errorf("contentVisualPlan presentation %s slide %d has invalid factRefs", layout.DeliverableID, slide.SlideNumber)
			}
			seenFacts[factID] = true
			closed := false
			for _, representation := range []string{"claim", "table", "chart", "diagram"} {
				if evidence[layout.DeliverableID+"\x00"+factID+"\x00"+representation] {
					closed = true
					break
				}
			}
			if !closed {
				return fmt.Errorf("contentVisualPlan presentation %s slide %d has no readback evidence for fact %s", layout.DeliverableID, slide.SlideNumber, factID)
			}
		}
		if slide.AllowSparse && slide.Role != "cover" && (slide.Role != "appendix" || slide.VisualForm != "image" || len(slide.AssetRefs) == 0) {
			return fmt.Errorf("contentVisualPlan presentation %s slide %d can exempt density only for a cover or a source-backed image appendix", layout.DeliverableID, slide.SlideNumber)
		}
		seenAssetRefs := map[string]bool{}
		for _, assetID := range slide.AssetRefs {
			asset, found := visualAssets[assetID]
			if !found || asset.ApprovalStatus == "rejected" || seenAssetRefs[assetID] {
				return fmt.Errorf("contentVisualPlan presentation %s slide %d has an invalid visual asset binding", layout.DeliverableID, slide.SlideNumber)
			}
			seenAssetRefs[assetID] = true
		}
		if visualAssetMode && (slide.VisualForm == "image" || slide.VisualForm == "product" || slide.VisualForm == "case") && len(slide.AssetRefs) == 0 {
			return fmt.Errorf("contentVisualPlan presentation %s slide %d omits its local visual asset", layout.DeliverableID, slide.SlideNumber)
		}
	}
	for number := 1; number <= len(layout.Slides); number++ {
		if !seenNumbers[number] {
			return fmt.Errorf("contentVisualPlan presentation %s slide claims are not contiguous", layout.DeliverableID)
		}
	}
	if len(layout.Slides) >= 4 && len(forms) < 3 {
		return fmt.Errorf("contentVisualPlan presentation %s does not vary visual form with business meaning", layout.DeliverableID)
	}
	return nil
}

func contentVisualBlockHasEvidence(evidence map[string]bool, deliverableID, factID, blockKind string) bool {
	representations := []string{"claim"}
	switch blockKind {
	case "table":
		representations = []string{"table"}
	case "chart":
		representations = []string{"chart"}
	case "diagram":
		representations = []string{"diagram"}
	case "kpi":
		representations = []string{"claim", "table"}
	}
	for _, representation := range representations {
		if evidence[deliverableID+"\x00"+factID+"\x00"+representation] {
			return true
		}
	}
	return false
}

func validateLivingDocument(project officeProject, sourceIDs, factIDs map[string]bool, deliverables map[string]officeProjectDeliverable, diagramIDs map[string]bool) error {
	living := project.LivingDocument
	if living.SchemaVersion != 1 || !officeProjectIDPattern.MatchString(living.LineageID) || living.UpdateMode != "affected_only" || len(living.Dependencies) == 0 {
		return errors.New("OfficeProject livingDocument contract is incomplete")
	}
	dependencyIDs := map[string]bool{}
	inbound := map[string]bool{}
	for _, dependency := range living.Dependencies {
		if !officeProjectIDPattern.MatchString(dependency.DependencyID) || dependencyIDs[dependency.DependencyID] {
			return fmt.Errorf("invalid or duplicate livingDocument dependency: %s", dependency.DependencyID)
		}
		dependencyIDs[dependency.DependencyID] = true
		validFrom := (dependency.FromType == "source" && sourceIDs[dependency.FromID]) ||
			(dependency.FromType == "fact" && factIDs[dependency.FromID]) ||
			(dependency.FromType == "brand" && dependency.FromID == project.Brand.ThemeID) ||
			(dependency.FromType == "communication" && project.CommunicationIntent != nil && dependency.FromID == project.CommunicationIntent.IntentID) ||
			(dependency.FromType == "enterprise_memory" && project.EnterpriseMemory != nil && dependency.FromID == project.EnterpriseMemory.MemoryID)
		validTo := (dependency.ToType == "deliverable" && deliverables[dependency.ToID].DeliverableID != "") ||
			(dependency.ToType == "diagram" && diagramIDs[dependency.ToID])
		if !validFrom || !validTo {
			return fmt.Errorf("livingDocument dependency %s has an unknown endpoint", dependency.DependencyID)
		}
		inbound[dependency.ToType+":"+dependency.ToID] = true
	}
	for id := range deliverables {
		if !deliverableHasLivingDependencyCoverage(id, deliverables, inbound, map[string]bool{}) {
			return fmt.Errorf("livingDocument omits dependency coverage for deliverable %s", id)
		}
	}
	for id := range diagramIDs {
		if !inbound["diagram:"+id] {
			return fmt.Errorf("livingDocument omits dependency coverage for diagram %s", id)
		}
	}
	return nil
}

// A derived PDF/SVG is governed by the same live-document inputs as its
// editable source. Requiring a duplicate source/fact edge for every derived
// representation creates a second dependency track and can drift from the
// authoritative editable deliverable. The impact engine already propagates
// affected state through DerivedFrom; validation must use the same closure.
func deliverableHasLivingDependencyCoverage(id string, deliverables map[string]officeProjectDeliverable, inbound map[string]bool, visiting map[string]bool) bool {
	if inbound["deliverable:"+id] {
		return true
	}
	item, found := deliverables[id]
	if !found || item.DerivedFrom == "" || visiting[id] {
		return false
	}
	visiting[id] = true
	covered := deliverableHasLivingDependencyCoverage(item.DerivedFrom, deliverables, inbound, visiting)
	delete(visiting, id)
	return covered
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func diagramContainsProjectFact(project officeProject, diagramID, factID, deliverableID string) bool {
	for _, binding := range project.Diagrams {
		identity, err := readDiagramIdentity(binding.Spec)
		if err != nil || identity.DiagramID != diagramID {
			continue
		}
		placed := false
		for _, placement := range binding.Placements {
			placed = placed || placement.DeliverableID == deliverableID
		}
		if !placed && binding.Export != nil && binding.Export.PDFPath != "" {
			for _, deliverable := range project.Deliverables {
				placed = placed || (deliverable.DeliverableID == deliverableID && deliverable.Format == "pdf")
			}
		}
		for _, fact := range identity.Facts {
			if placed && fact.FactID == factID {
				return true
			}
		}
	}
	return false
}

func readEnterpriseMemory(path string) (officeEnterpriseMemoryDefinition, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return officeEnterpriseMemoryDefinition{}, err
	}
	decoder := json.NewDecoder(strings.NewReader(string(body)))
	decoder.DisallowUnknownFields()
	decoder.UseNumber()
	var memory officeEnterpriseMemoryDefinition
	if err := decoder.Decode(&memory); err != nil {
		return officeEnterpriseMemoryDefinition{}, fmt.Errorf("invalid enterprise memory: %w", err)
	}
	if memory.SchemaVersion != 1 || !officeProjectIDPattern.MatchString(memory.MemoryID) || strings.TrimSpace(memory.Version) == "" {
		return officeEnterpriseMemoryDefinition{}, errors.New("enterprise memory identity is incomplete")
	}
	termKeys, factIDs, statementIDs, preferenceIDs := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	visualAssetIDs, visualPreferenceIDs, compositionIDs := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, term := range memory.Terminology {
		key := strings.ToLower(strings.TrimSpace(term.Term))
		if key == "" || strings.TrimSpace(term.Preferred) == "" || strings.TrimSpace(term.SourceRef) == "" || strings.TrimSpace(term.Authority) == "" || termKeys[key] {
			return officeEnterpriseMemoryDefinition{}, errors.New("enterprise memory contains an invalid or duplicate terminology entry")
		}
		termKeys[key] = true
	}
	for _, fact := range memory.OrganizationFacts {
		if !officeProjectIDPattern.MatchString(fact.MemoryFactID) || factIDs[fact.MemoryFactID] || strings.TrimSpace(fact.Key) == "" || len(fact.Value) == 0 || strings.TrimSpace(fact.SourceRef) == "" || strings.TrimSpace(fact.Authority) == "" || fact.Confidence < 0 || fact.Confidence > 1 {
			return officeEnterpriseMemoryDefinition{}, errors.New("enterprise memory contains an invalid or duplicate organization fact")
		}
		factIDs[fact.MemoryFactID] = true
	}
	for _, statement := range memory.RequiredStatements {
		if !officeProjectIDPattern.MatchString(statement.StatementID) || statementIDs[statement.StatementID] || strings.TrimSpace(statement.Text) == "" || strings.TrimSpace(statement.Scope) == "" || strings.TrimSpace(statement.SourceRef) == "" {
			return officeEnterpriseMemoryDefinition{}, errors.New("enterprise memory contains an invalid or duplicate required statement")
		}
		statementIDs[statement.StatementID] = true
	}
	for _, preference := range memory.ApprovedPreferences {
		if !officeProjectIDPattern.MatchString(preference.PreferenceID) || preferenceIDs[preference.PreferenceID] || strings.TrimSpace(preference.Key) == "" || strings.TrimSpace(preference.Value) == "" || strings.TrimSpace(preference.Scope) == "" || strings.TrimSpace(preference.SourceRef) == "" || strings.TrimSpace(preference.Authority) == "" {
			return officeEnterpriseMemoryDefinition{}, errors.New("enterprise memory contains an invalid or duplicate approved preference")
		}
		preferenceIDs[preference.PreferenceID] = true
	}
	validVisualRoles := map[string]bool{"logo": true, "product": true, "team": true, "screenshot": true, "case_photo": true, "icon": true, "evidence": true, "decorative": true}
	for _, asset := range memory.ApprovedVisualAssets {
		if !officeProjectIDPattern.MatchString(asset.AssetID) || visualAssetIDs[asset.AssetID] || !validVisualRoles[asset.Role] || strings.TrimSpace(asset.Scope) == "" || strings.TrimSpace(asset.SourceRef) == "" || strings.TrimSpace(asset.Authority) == "" {
			return officeEnterpriseMemoryDefinition{}, errors.New("enterprise memory contains an invalid or duplicate approved visual asset")
		}
		visualAssetIDs[asset.AssetID] = true
	}
	validVisualPreferenceKinds := map[string]bool{"crop": true, "cover": true, "chart_treatment": true, "image_treatment": true, "photography_style": true, "forbidden_style": true, "composition": true}
	for _, preference := range memory.VisualPreferences {
		if !officeProjectIDPattern.MatchString(preference.PreferenceID) || visualPreferenceIDs[preference.PreferenceID] || !validVisualPreferenceKinds[preference.Kind] || strings.TrimSpace(preference.Value) == "" || strings.TrimSpace(preference.Scope) == "" || strings.TrimSpace(preference.SourceRef) == "" || strings.TrimSpace(preference.Authority) == "" {
			return officeEnterpriseMemoryDefinition{}, errors.New("enterprise memory contains an invalid or duplicate visual preference")
		}
		visualPreferenceIDs[preference.PreferenceID] = true
	}
	validContentRoles := map[string]bool{"result": true, "trend": true, "product": true, "case": true, "process": true, "comparison": true, "risk": true, "action": true}
	for _, composition := range memory.ApprovedCompositions {
		if !officeProjectIDPattern.MatchString(composition.CompositionID) || compositionIDs[composition.CompositionID] || !validContentRoles[composition.ContentRole] || strings.TrimSpace(composition.Description) == "" || strings.TrimSpace(composition.Scope) == "" || strings.TrimSpace(composition.SourceRef) == "" || strings.TrimSpace(composition.Authority) == "" {
			return officeEnterpriseMemoryDefinition{}, errors.New("enterprise memory contains an invalid or duplicate approved composition")
		}
		seenAssetRefs := map[string]bool{}
		for _, assetID := range composition.AssetRefs {
			if !officeProjectIDPattern.MatchString(assetID) || seenAssetRefs[assetID] {
				return officeEnterpriseMemoryDefinition{}, errors.New("enterprise memory composition has invalid assetRefs")
			}
			seenAssetRefs[assetID] = true
		}
		compositionIDs[composition.CompositionID] = true
	}
	return memory, nil
}

func verifyEnterpriseMemory(project officeProject, projectDir string) (result, error) {
	if project.EnterpriseMemory == nil {
		return result{"configured": false}, nil
	}
	path := resolveProjectPath(projectDir, project.EnterpriseMemory.Definition)
	hash, err := fileSHA256(path)
	if err != nil || hash != project.EnterpriseMemory.SHA256 {
		return nil, errors.New("OfficeProject enterprise memory failed integrity verification")
	}
	memory, err := readEnterpriseMemory(path)
	if err != nil {
		return nil, err
	}
	if memory.MemoryID != project.EnterpriseMemory.MemoryID || memory.Version != project.EnterpriseMemory.Version {
		return nil, errors.New("OfficeProject enterprise memory identity does not match its binding")
	}
	allowedSources := map[string]bool{}
	for _, sourceID := range project.EnterpriseMemory.SourceRefs {
		allowedSources[sourceID] = true
	}
	selectedTerminology := 0
	for _, term := range memory.Terminology {
		if allowedSources[term.SourceRef] {
			selectedTerminology++
		}
	}
	selectedFacts := 0
	for _, fact := range memory.OrganizationFacts {
		if allowedSources[fact.SourceRef] {
			selectedFacts++
		}
	}
	selectedStatements := 0
	for _, statement := range memory.RequiredStatements {
		if allowedSources[statement.SourceRef] {
			selectedStatements++
		}
	}
	selectedPreferences := 0
	for _, preference := range memory.ApprovedPreferences {
		if allowedSources[preference.SourceRef] {
			selectedPreferences++
		}
	}
	projectAssets := map[string]officeVisualAsset{}
	for _, asset := range project.VisualAssets {
		projectAssets[asset.AssetID] = asset
	}
	selectedVisualAssets := 0
	for _, asset := range memory.ApprovedVisualAssets {
		if !allowedSources[asset.SourceRef] {
			continue
		}
		projectAsset, found := projectAssets[asset.AssetID]
		if !found || projectAsset.SourceRef != asset.SourceRef || projectAsset.ApprovalStatus != "approved" {
			return nil, errors.New("enterprise memory visual asset is not an approved, source-bound project asset")
		}
		selectedVisualAssets++
	}
	selectedVisualPreferences := 0
	for _, preference := range memory.VisualPreferences {
		if allowedSources[preference.SourceRef] {
			selectedVisualPreferences++
		}
	}
	selectedCompositions := 0
	for _, composition := range memory.ApprovedCompositions {
		if !allowedSources[composition.SourceRef] {
			continue
		}
		for _, assetID := range composition.AssetRefs {
			if _, found := projectAssets[assetID]; !found {
				return nil, errors.New("enterprise memory composition references an unavailable project asset")
			}
		}
		selectedCompositions++
	}
	return result{
		"configured": true, "memoryId": memory.MemoryID, "version": memory.Version, "sha256": hash,
		"terminologyCount": selectedTerminology, "organizationFactCount": selectedFacts,
		"requiredStatementCount": selectedStatements, "approvedPreferenceCount": selectedPreferences,
		"approvedVisualAssetCount": selectedVisualAssets, "visualPreferenceCount": selectedVisualPreferences,
		"approvedCompositionCount": selectedCompositions, "sourceRefs": project.EnterpriseMemory.SourceRefs,
	}, nil
}

func enterpriseMemoryValidateCommand(args []string) error {
	if len(args) != 1 {
		return errors.New(commandUsage("enterprise-memory-validate"))
	}
	path, err := absoluteExistingFile(args[0])
	if err != nil {
		return err
	}
	memory, err := readEnterpriseMemory(path)
	if err != nil {
		return err
	}
	hash, err := fileSHA256(path)
	if err != nil {
		return err
	}
	writeJSON(os.Stdout, result{"ok": true, "operation": "enterprise-memory-validate", "memoryId": memory.MemoryID, "version": memory.Version, "sha256": hash, "terminologyCount": len(memory.Terminology), "organizationFactCount": len(memory.OrganizationFacts), "requiredStatementCount": len(memory.RequiredStatements), "approvedPreferenceCount": len(memory.ApprovedPreferences), "approvedVisualAssetCount": len(memory.ApprovedVisualAssets), "visualPreferenceCount": len(memory.VisualPreferences), "approvedCompositionCount": len(memory.ApprovedCompositions)})
	return nil
}

func inspectOfficeCLIIssues(project officeProject, projectDir, officecli string) (map[string]any, []officeProjectIssue) {
	receipts := map[string]any{}
	findings := []officeProjectIssue{}
	if project.QualityPolicy == nil || !project.QualityPolicy.OfficeIssueReadback {
		return receipts, findings
	}
	severitySet := map[string]bool{}
	for _, severity := range project.QualityPolicy.BlockSeverities {
		severitySet[strings.ToLower(severity)] = true
	}
	if len(severitySet) == 0 {
		severitySet["error"] = true
	}
	subtypeSet := map[string]bool{}
	for _, subtype := range project.QualityPolicy.BlockSubtypes {
		subtypeSet[subtype] = true
	}
	for _, deliverable := range project.Deliverables {
		if deliverable.Format == "pdf" {
			continue
		}
		path := resolveProjectPath(projectDir, deliverable.Path)
		output, err := commandCombinedOutput(officecli, "view", path, "issues", "--json")
		_, _ = commandCombinedOutput(officecli, "close", path, "--json")
		if err != nil {
			findings = append(findings, officeProjectIssue{Code: "quality.office_issue_readback_failed", DeliverableID: deliverable.DeliverableID, Message: strings.TrimSpace(output)})
			continue
		}
		var envelope officeCLIIssuesEnvelope
		if err := json.Unmarshal([]byte(output), &envelope); err != nil || !envelope.Success {
			findings = append(findings, officeProjectIssue{Code: "quality.office_issue_receipt_invalid", DeliverableID: deliverable.DeliverableID, Message: "OfficeCLI returned an invalid issue receipt"})
			continue
		}
		blocking := []officeCLIIssue{}
		for _, issue := range envelope.Data.Issues {
			if officeIssueBlocksDelivery(issue, severitySet, subtypeSet) {
				blocking = append(blocking, issue)
				findings = append(findings, officeProjectIssue{Code: "quality.office_issue." + issue.Subtype, DeliverableID: deliverable.DeliverableID, Message: issue.Path + ": " + issue.Message})
			}
		}
		receipts[deliverable.DeliverableID] = result{"count": envelope.Data.Count, "issues": envelope.Data.Issues, "blockingCount": len(blocking), "blockingIssues": blocking}
	}
	return receipts, findings
}

func officeIssueBlocksDelivery(issue officeCLIIssue, severitySet, subtypeSet map[string]bool) bool {
	if mandatoryOfficeQualitySubtypes[issue.Subtype] {
		return true
	}
	return severitySet[officeIssueSeverity(issue.Severity)] && (len(subtypeSet) == 0 || subtypeSet[issue.Subtype])
}

func officeIssueSeverity(value any) string {
	switch typed := value.(type) {
	case string:
		return strings.ToLower(typed)
	case float64:
		switch int(typed) {
		case 0:
			return "error"
		case 1:
			return "warning"
		case 2:
			return "info"
		}
	}
	return "unknown"
}

func inspectEvidenceBindings(project officeProject, projectDir, sourceDir, officecli string, texts, hashes map[string]string) ([]result, []officeProjectObservation, []officeProjectIssue) {
	receipts := []result{}
	observations := []officeProjectObservation{}
	issues := []officeProjectIssue{}
	if len(project.EvidenceChain) == 0 {
		return receipts, observations, issues
	}
	facts := map[string]officeProjectFact{}
	for _, fact := range project.Facts {
		facts[fact.FactID] = fact
	}
	deliverables := map[string]officeProjectDeliverable{}
	for _, deliverable := range project.Deliverables {
		deliverables[deliverable.DeliverableID] = deliverable
	}
	sources := map[string]officeProjectSource{}
	for _, source := range project.Sources {
		sources[source.SourceID] = source
	}
	for _, binding := range project.EvidenceChain {
		status := "passed"
		value := ""
		if binding.Representation == "diagram" {
			receipts = append(receipts, result{"evidenceId": binding.EvidenceID, "factId": binding.FactID, "deliverableId": binding.DeliverableID, "representation": binding.Representation, "diagramId": binding.DiagramID, "status": status, "verification": "DiagramSpec fact closure; native/SVG/PDF readback is reported by diagramInspection"})
			continue
		}
		observation, issue := extractProjectEndpoint(officeProjectEndpoint{DeliverableID: binding.DeliverableID, Pattern: binding.Pattern}, texts, hashes)
		if issue != "" {
			status = "failed"
			issues = append(issues, officeProjectIssue{Code: "trace.evidence_missing", DeliverableID: binding.DeliverableID, RuleID: binding.EvidenceID, Message: issue})
		} else {
			value = observation.Value
			observations = append(observations, observation)
			actual, _ := json.Marshal(observation.Value)
			expected := officeProjectFactComparisonValue(facts[binding.FactID], binding.Kind)
			equal, err := consistencyValuesEqual(binding.Kind, expected, actual)
			if err != nil || !equal {
				status = "failed"
				message := "visible representation does not match its authoritative fact"
				if err != nil {
					message = err.Error()
				}
				issues = append(issues, officeProjectIssue{Code: "trace.fact_mismatch", DeliverableID: binding.DeliverableID, RuleID: binding.EvidenceID, Message: message})
			}
		}
		if binding.ObjectPath != "" {
			path := resolveProjectPath(projectDir, deliverables[binding.DeliverableID].Path)
			output, err := commandCombinedOutput(officecli, "get", path, binding.ObjectPath, "--json")
			_, _ = commandCombinedOutput(officecli, "close", path, "--json")
			if err != nil || !jsonEnvelopeSucceeded(output) {
				status = "failed"
				issues = append(issues, officeProjectIssue{Code: "trace.chart_object_missing", DeliverableID: binding.DeliverableID, RuleID: binding.EvidenceID, Message: "chart object path was not independently readable: " + binding.ObjectPath})
			}
			if binding.SeriesIndex != nil {
				traceReceipt, traceErr := inspectChartEvidenceTrace(officecli, path, resolveProjectPath(sourceDir, sources[binding.SourceRef].Path), binding, facts[binding.FactID])
				if traceErr != nil {
					status = "failed"
					issues = append(issues, officeProjectIssue{Code: "trace.chart_semantics_mismatch", DeliverableID: binding.DeliverableID, RuleID: binding.EvidenceID, Message: traceErr.Error()})
				} else {
					receipts = append(receipts, traceReceipt)
				}
			}
		}
		receipts = append(receipts, result{"evidenceId": binding.EvidenceID, "factId": binding.FactID, "deliverableId": binding.DeliverableID, "representation": binding.Representation, "representationChoiceId": binding.RepresentationChoiceID, "purpose": binding.Purpose, "pattern": binding.Pattern, "objectPath": binding.ObjectPath, "observedValue": value, "status": status})
	}
	return receipts, observations, issues
}

func inspectChartEvidenceTrace(officecli, documentPath, sourcePath string, binding officeEvidenceBinding, fact officeProjectFact) (result, error) {
	chart, err := officeCLIGetData(officecli, documentPath, binding.ObjectPath)
	if err != nil {
		return nil, err
	}
	chartMap := findJSONObjectWithKey(chart, "series")
	if chartMap == nil {
		chartMap = findJSONObjectWithValue(chart, "type", "chart")
	}
	if chartMap == nil {
		return nil, errors.New("chart readback is not an object")
	}
	series, ok := chartMap["series"].([]any)
	categories, categoriesOK := chartMap["categories"].([]any)
	if !ok {
		series, ok = chartMap["children"].([]any)
		if format, formatOK := chartMap["format"].(map[string]any); formatOK {
			if text, textOK := format["categories"].(string); textOK {
				for _, item := range strings.Split(text, ",") {
					categories = append(categories, strings.TrimSpace(item))
				}
				categoriesOK = true
			}
		}
	}
	if !ok || *binding.SeriesIndex >= len(series) {
		return nil, errors.New("chart series index is out of range")
	}
	seriesMap, ok := series[*binding.SeriesIndex].(map[string]any)
	if !ok {
		return nil, errors.New("chart series readback is invalid")
	}
	seriesName := strings.TrimSpace(findJSONString(seriesMap, "name"))
	if seriesName == "" {
		seriesName = strings.TrimSpace(findJSONString(seriesMap, "text"))
	}
	if binding.SeriesName != "" && seriesName != binding.SeriesName {
		return nil, fmt.Errorf("chart series name %q does not match declared business series %q", seriesName, binding.SeriesName)
	}
	values, ok := seriesMap["values"].([]any)
	if !ok {
		if format, formatOK := seriesMap["format"].(map[string]any); formatOK {
			if text, textOK := format["values"].(string); textOK {
				for _, item := range strings.Split(text, ",") {
					values = append(values, strings.TrimSpace(item))
				}
				ok = true
			}
		}
	}
	if !ok || *binding.ValueIndex >= len(values) {
		return nil, errors.New("chart value index is out of range")
	}
	if !categoriesOK || *binding.ValueIndex >= len(categories) || fmt.Sprint(categories[*binding.ValueIndex]) != binding.Category {
		return nil, errors.New("chart category does not match the declared business category")
	}
	factNumber, err := rawJSONNumber(fact.Value)
	if err != nil {
		return nil, errors.New("chart trace fact must be numeric")
	}
	chartNumber, err := anyNumber(values[*binding.ValueIndex])
	if err != nil || !numbersNear(chartNumber, factNumber) {
		return nil, errors.New("chart series value does not match the authoritative fact")
	}
	formulaData, err := officeCLIGetData(officecli, documentPath, binding.FormulaPath)
	if err != nil {
		return nil, err
	}
	formula := findJSONString(formulaData, "formula")
	matched, _ := regexp.MatchString(binding.FormulaPattern, formula)
	if !matched {
		return nil, errors.New("chart helper formula is not traceable to the declared source cell")
	}
	sourceData, err := officeCLIGetData(officecli, sourcePath, binding.SourceObjectPath)
	if err != nil {
		return nil, err
	}
	sourceNumber, err := findJSONNumber(sourceData, "value")
	if err != nil {
		sourceNumber, err = findJSONNumber(sourceData, "number")
	}
	if err != nil {
		sourceNumber, err = findJSONNumber(sourceData, "text")
	}
	if err != nil || !numbersNear(sourceNumber/binding.SourceScale, factNumber) {
		return nil, errors.New("source cell value does not reconcile with the chart fact and scale")
	}
	return result{"evidenceId": binding.EvidenceID, "status": "passed", "verification": "source cell -> formula -> chart category and named series -> conclusion", "sourceRef": binding.SourceRef, "sourceObjectPath": binding.SourceObjectPath, "sourceValue": sourceNumber, "scale": binding.SourceScale, "formulaPath": binding.FormulaPath, "formula": formula, "seriesName": seriesName, "category": binding.Category, "chartValue": chartNumber, "factValue": factNumber}, nil
}

func officeCLIGetData(officecli, path, objectPath string) (any, error) {
	defer func() { _, _ = commandCombinedOutput(officecli, "close", path, "--json") }()
	output, err := commandCombinedOutput(officecli, "get", path, objectPath, "--depth", "12", "--json")
	if err != nil {
		return nil, fmt.Errorf("Office object readback failed: %s", strings.TrimSpace(output))
	}
	var envelope struct {
		Success bool `json:"success"`
		Data    any  `json:"data"`
	}
	if json.Unmarshal([]byte(output), &envelope) != nil || !envelope.Success || envelope.Data == nil {
		return nil, errors.New("Office object readback receipt is invalid")
	}
	return envelope.Data, nil
}

func rawJSONNumber(value json.RawMessage) (float64, error) {
	var number float64
	err := json.Unmarshal(value, &number)
	return number, err
}
func anyNumber(value any) (float64, error) {
	switch typed := value.(type) {
	case float64:
		return typed, nil
	case json.Number:
		return typed.Float64()
	case string:
		return strconv.ParseFloat(strings.ReplaceAll(typed, ",", ""), 64)
	default:
		return 0, errors.New("not numeric")
	}
}
func numbersNear(left, right float64) bool {
	difference := left - right
	if difference < 0 {
		difference = -difference
	}
	scale := left
	if scale < 0 {
		scale = -scale
	}
	if scale < 1 {
		scale = 1
	}
	return difference <= scale*1e-9
}
func findJSONString(value any, key string) string {
	if object, ok := value.(map[string]any); ok {
		if text, ok := object[key].(string); ok {
			return text
		}
		for _, child := range object {
			if found := findJSONString(child, key); found != "" {
				return found
			}
		}
	}
	if list, ok := value.([]any); ok {
		for _, child := range list {
			if found := findJSONString(child, key); found != "" {
				return found
			}
		}
	}
	return ""
}
func findJSONNumber(value any, key string) (float64, error) {
	if object, ok := value.(map[string]any); ok {
		if raw, found := object[key]; found {
			if number, err := anyNumber(raw); err == nil {
				return number, nil
			}
		}
		for _, child := range object {
			if number, err := findJSONNumber(child, key); err == nil {
				return number, nil
			}
		}
	}
	if list, ok := value.([]any); ok {
		for _, child := range list {
			if number, err := findJSONNumber(child, key); err == nil {
				return number, nil
			}
		}
	}
	return 0, errors.New("numeric key not found")
}

func findJSONObjectWithKey(value any, key string) map[string]any {
	if object, ok := value.(map[string]any); ok {
		if _, found := object[key]; found {
			return object
		}
		for _, child := range object {
			if found := findJSONObjectWithKey(child, key); found != nil {
				return found
			}
		}
	}
	if list, ok := value.([]any); ok {
		for _, child := range list {
			if found := findJSONObjectWithKey(child, key); found != nil {
				return found
			}
		}
	}
	return nil
}

func findJSONObjectWithValue(value any, key, expected string) map[string]any {
	if object, ok := value.(map[string]any); ok {
		if actual, found := object[key].(string); found && actual == expected {
			return object
		}
		for _, child := range object {
			if found := findJSONObjectWithValue(child, key, expected); found != nil {
				return found
			}
		}
	}
	if list, ok := value.([]any); ok {
		for _, child := range list {
			if found := findJSONObjectWithValue(child, key, expected); found != nil {
				return found
			}
		}
	}
	return nil
}

func jsonEnvelopeSucceeded(output string) bool {
	var envelope struct {
		Success bool            `json:"success"`
		Data    json.RawMessage `json:"data"`
	}
	return json.Unmarshal([]byte(output), &envelope) == nil && envelope.Success && len(envelope.Data) > 0 && string(envelope.Data) != "null"
}

func projectImpactCommand(args []string) error {
	if len(args) != 2 {
		return errors.New(commandUsage("project-impact"))
	}
	previous, _, err := readOfficeProject(args[0])
	if err != nil {
		return err
	}
	current, _, err := readOfficeProject(args[1])
	if err != nil {
		return err
	}
	impact, err := calculateProjectImpact(previous, current)
	if err != nil {
		return err
	}
	writeJSON(os.Stdout, result{"ok": true, "operation": "project-impact", "lineageId": current.LivingDocument.LineageID, "fromRevision": previous.Revision, "toRevision": current.Revision, "changedInputs": impact.ChangedInputs, "affectedAgentStages": impact.AffectedAgentStages, "reusedAgentStages": impact.ReusedAgentStages, "agentStageReasons": impact.AgentStageReasons, "affectedDeliverables": impact.AffectedDeliverables, "unaffectedDeliverables": impact.UnaffectedDeliverables, "affectedDiagrams": impact.AffectedDiagrams, "reasons": impact.Reasons})
	return nil
}

func projectPlanCommand(args []string) error {
	opts, positional, err := parseOptions(args)
	if err != nil || len(positional) != 1 {
		return errors.New(commandUsage("project-plan"))
	}
	project, _, err := readOfficeProject(positional[0])
	if err != nil {
		return err
	}
	affected := []string{}
	reused := []string{}
	affectedAgentStages := []string{}
	reusedAgentStages := []string{}
	agentStageReasons := map[string][]string{}
	reasons := map[string][]string{}
	if opts["previous-project"] != "" {
		previous, _, readErr := readOfficeProject(opts["previous-project"])
		if readErr != nil {
			return readErr
		}
		impact, impactErr := calculateProjectImpact(previous, project)
		if impactErr != nil {
			return impactErr
		}
		affected, reused, reasons = impact.AffectedDeliverables, impact.UnaffectedDeliverables, impact.Reasons
		affectedAgentStages, reusedAgentStages, agentStageReasons = impact.AffectedAgentStages, impact.ReusedAgentStages, impact.AgentStageReasons
	} else {
		for _, deliverable := range project.Deliverables {
			affected = append(affected, deliverable.DeliverableID)
		}
		if project.AgentProduction != nil {
			for _, stage := range project.AgentProduction.Stages {
				affectedAgentStages = append(affectedAgentStages, stage.StageID)
			}
		}
	}
	changes := []result{}
	for _, deliverable := range project.Deliverables {
		mode := "create_from_template"
		if deliverable.Format == "pdf" {
			mode = "derive_pdf"
		} else if deliverable.BaselineSourceID != "" {
			mode = "modify_existing"
		}
		changes = append(changes, result{"deliverableId": deliverable.DeliverableID, "mode": mode, "path": deliverable.Path, "baselineSourceId": deliverable.BaselineSourceID, "editScript": deliverable.EditScript, "editScriptSha256": deliverable.EditScriptSHA256, "requiredChecks": deliverable.RequiredChecks})
	}
	rollbackPath := ""
	if opts["out-dir"] != "" {
		absolute, absErr := filepath.Abs(opts["out-dir"])
		if absErr != nil {
			return absErr
		}
		rollbackPath = absolute + ".rollback"
	}
	writeJSON(os.Stdout, result{"ok": true, "operation": "project-plan", "projectId": project.ProjectID, "revision": project.Revision, "affectedAgentStages": affectedAgentStages, "reusedAgentStages": reusedAgentStages, "agentStageReasons": agentStageReasons, "affectedDeliverables": affected, "reusedDeliverables": reused, "reasons": reasons, "changes": changes, "humanReviewPoints": func() any {
		if project.CommunicationIntent == nil {
			return []any{}
		}
		return project.CommunicationIntent.HumanReviewPoints
	}(), "rollbackDirectory": rollbackPath})
	return nil
}

func projectRollbackCommand(args []string) error {
	opts, positional, err := parseOptions(args)
	if err != nil || len(positional) != 0 || opts["out-dir"] == "" {
		return errors.New(commandUsage("project-rollback"))
	}
	target, err := filepath.Abs(opts["out-dir"])
	if err != nil {
		return err
	}
	rollback := target + ".rollback"
	if info, statErr := os.Stat(target); statErr != nil || !info.IsDir() {
		return errors.New("current OfficeProject output directory was not found")
	}
	if info, statErr := os.Stat(rollback); statErr != nil || !info.IsDir() {
		return errors.New("rollback OfficeProject output directory was not found")
	}
	swap := target + ".rollback-swap"
	if _, statErr := os.Stat(swap); !errors.Is(statErr, os.ErrNotExist) {
		return errors.New("rollback swap path already exists; manual recovery is required")
	}
	if err := os.Rename(target, swap); err != nil {
		return fmt.Errorf("stage current output for rollback: %w", err)
	}
	if err := os.Rename(rollback, target); err != nil {
		_ = os.Rename(swap, target)
		return fmt.Errorf("restore rollback output: %w", err)
	}
	if err := os.Rename(swap, rollback); err != nil {
		return fmt.Errorf("preserve replaced output as redo state: %w", err)
	}
	writeJSON(os.Stdout, result{"ok": true, "operation": "project-rollback", "outputDirectory": target, "redoDirectory": rollback})
	return nil
}

type officeProjectImpact struct {
	ChangedInputs          []string
	AffectedAgentStages    []string
	ReusedAgentStages      []string
	AgentStageReasons      map[string][]string
	AffectedDeliverables   []string
	UnaffectedDeliverables []string
	AffectedDiagrams       []string
	AffectedSet            map[string]bool
	Reasons                map[string][]string
}

func calculateProjectImpact(previous, current officeProject) (officeProjectImpact, error) {
	if previous.LivingDocument == nil || current.LivingDocument == nil || previous.LivingDocument.LineageID != current.LivingDocument.LineageID {
		return officeProjectImpact{}, errors.New("project-impact requires two revisions of the same livingDocument lineage")
	}
	if current.LivingDocument.ParentRevision != previous.Revision {
		return officeProjectImpact{}, errors.New("current livingDocument parentRevision does not match the previous project revision")
	}
	changed := changedProjectInputs(previous, current)
	reasons := map[string][]string{}
	affectedDeliverables := map[string]bool{}
	affectedDiagrams := map[string]bool{}
	for _, dependency := range current.LivingDocument.Dependencies {
		key := dependency.FromType + ":" + dependency.FromID
		if !changed[key] {
			continue
		}
		target := dependency.ToType + ":" + dependency.ToID
		reasons[target] = append(reasons[target], key)
		if dependency.ToType == "deliverable" {
			affectedDeliverables[dependency.ToID] = true
		} else {
			affectedDiagrams[dependency.ToID] = true
		}
	}
	previousDeliverables := map[string]officeProjectDeliverable{}
	for _, item := range previous.Deliverables {
		previousDeliverables[item.DeliverableID] = item
	}
	for _, item := range current.Deliverables {
		before, found := previousDeliverables[item.DeliverableID]
		if !found || !jsonEquivalent(before, item) {
			affectedDeliverables[item.DeliverableID] = true
			reasons["deliverable:"+item.DeliverableID] = append(reasons["deliverable:"+item.DeliverableID], "deliverable:contract")
		}
	}
	for changedNow := true; changedNow; {
		changedNow = false
		for _, item := range current.Deliverables {
			if item.DerivedFrom != "" && affectedDeliverables[item.DerivedFrom] && !affectedDeliverables[item.DeliverableID] {
				affectedDeliverables[item.DeliverableID] = true
				reasons["deliverable:"+item.DeliverableID] = append(reasons["deliverable:"+item.DeliverableID], "deliverable:"+item.DerivedFrom)
				changedNow = true
			}
		}
	}
	for _, diagram := range current.Diagrams {
		identity, _ := readDiagramIdentity(diagram.Spec)
		if !affectedDiagrams[identity.DiagramID] {
			continue
		}
		for _, placement := range diagram.Placements {
			affectedDeliverables[placement.DeliverableID] = true
			reasons["deliverable:"+placement.DeliverableID] = append(reasons["deliverable:"+placement.DeliverableID], "diagram:"+identity.DiagramID)
		}
	}
	affectedDeliverableList, unaffectedDeliverableList := []string{}, []string{}
	for _, item := range current.Deliverables {
		if affectedDeliverables[item.DeliverableID] {
			affectedDeliverableList = append(affectedDeliverableList, item.DeliverableID)
		} else {
			unaffectedDeliverableList = append(unaffectedDeliverableList, item.DeliverableID)
		}
	}
	affectedDiagramList := []string{}
	for id := range affectedDiagrams {
		affectedDiagramList = append(affectedDiagramList, id)
	}
	sort.Strings(affectedDeliverableList)
	sort.Strings(unaffectedDeliverableList)
	sort.Strings(affectedDiagramList)
	affectedAgentStages, reusedAgentStages, agentStageReasons := calculateAgentProductionImpact(previous.AgentProduction, current.AgentProduction, changed)
	return officeProjectImpact{ChangedInputs: sortedKeys(changed), AffectedAgentStages: affectedAgentStages, ReusedAgentStages: reusedAgentStages, AgentStageReasons: agentStageReasons, AffectedDeliverables: affectedDeliverableList, UnaffectedDeliverables: unaffectedDeliverableList, AffectedDiagrams: affectedDiagramList, AffectedSet: affectedDeliverables, Reasons: reasons}, nil
}

func changedProjectInputs(previous, current officeProject) map[string]bool {
	changed := map[string]bool{}
	previousSources := map[string]officeProjectSource{}
	for _, item := range previous.Sources {
		previousSources[item.SourceID] = item
	}
	for _, item := range current.Sources {
		if before, ok := previousSources[item.SourceID]; !ok || before.SHA256 != item.SHA256 {
			changed["source:"+item.SourceID] = true
		}
	}
	previousFacts := map[string]officeProjectFact{}
	for _, item := range previous.Facts {
		previousFacts[item.FactID] = item
	}
	for _, item := range current.Facts {
		if before, ok := previousFacts[item.FactID]; !ok || !jsonEquivalent(before, item) {
			changed["fact:"+item.FactID] = true
		}
	}
	if !jsonEquivalent(previous.Brand, current.Brand) {
		changed["brand:"+current.Brand.ThemeID] = true
	}
	if !jsonEquivalent(previous.CommunicationIntent, current.CommunicationIntent) && current.CommunicationIntent != nil {
		changed["communication:"+current.CommunicationIntent.IntentID] = true
	}
	if !jsonEquivalent(previous.EnterpriseMemory, current.EnterpriseMemory) && current.EnterpriseMemory != nil {
		changed["enterprise_memory:"+current.EnterpriseMemory.MemoryID] = true
	}
	return changed
}

func jsonEquivalent(left, right any) bool {
	a, _ := json.Marshal(left)
	b, _ := json.Marshal(right)
	return string(a) == string(b)
}

func sortedKeys(values map[string]bool) []string {
	keys := make([]string, 0, len(values))
	for key, changed := range values {
		if changed {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	return keys
}
