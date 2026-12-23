package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

type officeProject struct {
	SchemaVersion       int                        `json:"schemaVersion"`
	ProjectID           string                     `json:"projectId"`
	Title               string                     `json:"title"`
	Locale              string                     `json:"locale"`
	Revision            string                     `json:"revision"`
	Goal                officeProjectGoal          `json:"goal"`
	Sources             []officeProjectSource      `json:"sources"`
	Facts               []officeProjectFact        `json:"facts"`
	MaterialBundle      *officeMaterialBundle      `json:"materialBundle,omitempty"`
	VisualAssets        []officeVisualAsset        `json:"visualAssets,omitempty"`
	CommunicationIntent *officeCommunicationIntent `json:"communicationIntent,omitempty"`
	ContentVisualPlan   *officeContentVisualPlan   `json:"contentVisualPlan,omitempty"`
	AgentProduction     *officeAgentProduction     `json:"agentProduction,omitempty"`
	Brand               officeProjectBrand         `json:"brand"`
	Templates           []officeProjectTemplate    `json:"templates"`
	Records             []officeProjectRecord      `json:"records"`
	Deliverables        []officeProjectDeliverable `json:"deliverables"`
	Diagrams            []officeProjectDiagram     `json:"diagrams,omitempty"`
	ConsistencyRules    []officeProjectRule        `json:"consistencyRules"`
	ExecutionOrder      []string                   `json:"executionOrder"`
	AcceptancePolicy    officeAcceptancePolicy     `json:"acceptancePolicy"`
	ImportProvenance    []officeImportProvenance   `json:"importProvenance,omitempty"`
	EnterpriseMemory    *officeEnterpriseMemory    `json:"enterpriseMemory,omitempty"`
	EvidenceChain       []officeEvidenceBinding    `json:"evidenceChain,omitempty"`
	LivingDocument      *officeLivingDocument      `json:"livingDocument,omitempty"`
	QualityPolicy       *officeQualityPolicy       `json:"qualityPolicy,omitempty"`
}

type officeProjectExecutionCheckpoint struct {
	SchemaVersion   int                                      `json:"schemaVersion"`
	ProjectID       string                                   `json:"projectId"`
	ProjectSHA256   string                                   `json:"projectSha256"`
	OutputDir       string                                   `json:"outputDirectory"`
	Completed       map[string]officeProjectCheckpointOutput `json:"completed"`
	Stages          map[string]officeProjectStageCheckpoint  `json:"stages,omitempty"`
	ApprovedReviews map[string]bool                          `json:"approvedReviews,omitempty"`
}

type officeProjectCheckpointOutput struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

type officeProjectStageCheckpoint struct {
	StageID        string `json:"stageId"`
	InputSHA256    string `json:"inputSha256"`
	ConfigSHA256   string `json:"configSha256"`
	ArtifactSHA256 string `json:"artifactSha256"`
	Status         string `json:"status"`
}

type officeProjectGoal struct {
	Instruction                string   `json:"instruction"`
	TargetFormats              []string `json:"targetFormats"`
	ProjectPhase               string   `json:"projectPhase,omitempty"`
	NeedsCrossFileConsistency  bool     `json:"needsCrossFileConsistency"`
	ConsolidateSources         bool     `json:"consolidateSources"`
	PreserveBrand              bool     `json:"preserveBrand"`
	ForceSmartDelivery         bool     `json:"forceSmartDelivery"`
	DeliveryScenario           string   `json:"deliveryScenario,omitempty"`
	ModifyExisting             bool     `json:"modifyExisting,omitempty"`
	DiagramSpecVersion         *int     `json:"diagramSpecVersion,omitempty"`
	DiagramPolicy              string   `json:"diagramPolicy,omitempty"`
	QualityEngineVersion       *int     `json:"qualityEngineVersion,omitempty"`
	LivingDocumentVersion      *int     `json:"livingDocumentVersion,omitempty"`
	EnterpriseMemoryVersion    *int     `json:"enterpriseMemoryVersion,omitempty"`
	MaterialBundleVersion      *int     `json:"materialBundleVersion,omitempty"`
	ContentVisualEngineVersion *int     `json:"contentVisualEngineVersion,omitempty"`
	AdaptiveCompositionVersion *int     `json:"adaptiveCompositionVersion,omitempty"`
	VisualAssetEngineVersion   *int     `json:"visualAssetEngineVersion,omitempty"`
	AgentProductionVersion     *int     `json:"agentProductionVersion,omitempty"`
	AgentReviewMode            string   `json:"agentReviewMode,omitempty"`
}

type officeProjectSource struct {
	SourceID      string                 `json:"sourceId"`
	Path          string                 `json:"path,omitempty"`
	SHA256        string                 `json:"sha256"`
	Format        string                 `json:"format"`
	Title         string                 `json:"title"`
	PageCount     *int                   `json:"pageCount,omitempty"`
	SheetCount    *int                   `json:"sheetCount,omitempty"`
	SlideCount    *int                   `json:"slideCount,omitempty"`
	MarkdownPath  string                 `json:"markdownPath,omitempty"`
	OutputSHA256  string                 `json:"outputSha256,omitempty"`
	Origin        string                 `json:"origin,omitempty"`
	SourceKind    string                 `json:"sourceKind,omitempty"`
	Sections      []officeProjectSection `json:"sections,omitempty"`
	Tables        []officeProjectTable   `json:"tables,omitempty"`
	Role          string                 `json:"role,omitempty"`
	UseAsBaseline bool                   `json:"useAsBaseline,omitempty"`
}

type officeProjectSection struct {
	Heading    string  `json:"heading"`
	Summary    string  `json:"summary"`
	Location   string  `json:"location"`
	Confidence float64 `json:"confidence"`
}

type officeProjectTable struct {
	Name       string   `json:"name"`
	Location   string   `json:"location"`
	Columns    []string `json:"columns"`
	RowCount   int      `json:"rowCount"`
	Summary    string   `json:"summary"`
	Confidence float64  `json:"confidence"`
}

type officeProjectFact struct {
	FactID     string          `json:"factId"`
	Key        string          `json:"key"`
	Value      json.RawMessage `json:"value"`
	ValueType  string          `json:"valueType,omitempty"`
	Display    string          `json:"display,omitempty"`
	Unit       string          `json:"unit,omitempty"`
	Authority  string          `json:"authority"`
	Provenance string          `json:"provenance"`
	Confidence float64         `json:"confidence"`
}

type officeCommunicationIntent struct {
	SchemaVersion         int                          `json:"schemaVersion"`
	IntentID              string                       `json:"intentId"`
	Audience              officeCommunicationAudience  `json:"audience"`
	DecisionGoal          officeCommunicationDecision  `json:"decisionGoal"`
	CoreMessage           string                       `json:"coreMessage"`
	InformationPriority   officeInformationPriority    `json:"informationPriority"`
	EvidenceRefs          []string                     `json:"evidenceRefs"`
	RepresentationChoices []officeRepresentationChoice `json:"representationChoices"`
	DensityBudget         officeCommunicationDensity   `json:"densityBudget"`
	ActionContract        []officeCommunicationAction  `json:"actionContract"`
	HumanReviewPoints     []officeCommunicationReview  `json:"humanReviewPoints"`
	VisualDirection       *officeVisualDirection       `json:"visualDirection,omitempty"`
}

type officeVisualDirection struct {
	Objective           string                   `json:"objective"`
	Tone                []string                 `json:"tone"`
	Hierarchy           string                   `json:"hierarchy"`
	CompositionGuidance string                   `json:"compositionGuidance"`
	ImageryPolicy       string                   `json:"imageryPolicy"`
	Constraints         []officeVisualConstraint `json:"constraints"`
	Exclusions          []string                 `json:"exclusions"`
	AssumedDefaults     []string                 `json:"assumedDefaults"`
}

type officeVisualConstraint struct {
	ConstraintID  string   `json:"constraintId"`
	Statement     string   `json:"statement"`
	Source        string   `json:"source"`
	Priority      string   `json:"priority"`
	TargetFormats []string `json:"targetFormats"`
}

type officeCommunicationAudience struct {
	Primary           string `json:"primary"`
	ProfessionalLevel string `json:"professionalLevel"`
	ReadingScenario   string `json:"readingScenario"`
}

type officeCommunicationDecision struct {
	Mode      string `json:"mode"`
	Statement string `json:"statement"`
}

type officeInformationPriority struct {
	Core       []string `json:"core"`
	Supporting []string `json:"supporting"`
	Appendix   []string `json:"appendix"`
}

type officeRepresentationChoice struct {
	ChoiceID        string   `json:"choiceId"`
	Representation  string   `json:"representation"`
	Purpose         string   `json:"purpose"`
	Rationale       string   `json:"rationale"`
	InformationTier string   `json:"informationTier"`
	FactRefs        []string `json:"factRefs"`
	TargetFormats   []string `json:"targetFormats"`
	DiagramID       string   `json:"diagramId,omitempty"`
}

type officeCommunicationDensity struct {
	MaxPages           *int   `json:"maxPages,omitempty"`
	MaxNodesPerDiagram int    `json:"maxNodesPerDiagram"`
	BodyDensity        string `json:"bodyDensity"`
	OverflowStrategy   string `json:"overflowStrategy"`
}

type officeCommunicationAction struct {
	ActionID           string   `json:"actionId"`
	Action             string   `json:"action"`
	Owner              string   `json:"owner"`
	Timeframe          string   `json:"timeframe"`
	AcceptanceCriteria string   `json:"acceptanceCriteria"`
	FactRefs           []string `json:"factRefs"`
	Milestones         []string `json:"milestones,omitempty"`
	Resources          []string `json:"resources,omitempty"`
	Dependencies       []string `json:"dependencies,omitempty"`
	Threshold          string   `json:"threshold,omitempty"`
	Escalation         string   `json:"escalation,omitempty"`
}

type officeCommunicationReview struct {
	ReviewID  string   `json:"reviewId"`
	Question  string   `json:"question"`
	Rationale string   `json:"rationale"`
	Blocking  bool     `json:"blocking"`
	FactRefs  []string `json:"factRefs"`
}

type officeProjectBrand struct {
	ThemeID       string           `json:"themeId"`
	Version       string           `json:"version"`
	Definition    string           `json:"definition"`
	Profile       string           `json:"profile,omitempty"`
	ProfileSHA256 string           `json:"profileSha256,omitempty"`
	SourceRef     string           `json:"sourceRef,omitempty"`
	Seed          *officeBrandSeed `json:"seed,omitempty"`
}

type officeBrandSeed struct {
	SchemaVersion   int      `json:"schemaVersion"`
	SeedID          string   `json:"seedId"`
	SourceSHA256    string   `json:"sourceSha256"`
	Dark            string   `json:"dark"`
	Light           string   `json:"light"`
	Primary         string   `json:"primary"`
	Secondary       string   `json:"secondary"`
	Accent          string   `json:"accent"`
	HeadingLatin    string   `json:"headingLatin"`
	HeadingEastAsia string   `json:"headingEastAsia"`
	BodyLatin       string   `json:"bodyLatin"`
	BodyEastAsia    string   `json:"bodyEastAsia"`
	TypeScale       []string `json:"typeScale"`
	ChartPalette    []string `json:"chartPalette"`
	LogoPresent     bool     `json:"logoPresent"`
}

type officeTheme struct {
	SchemaVersion int               `json:"schemaVersion"`
	ThemeID       string            `json:"themeId"`
	Version       string            `json:"version"`
	DisplayName   string            `json:"displayName"`
	Colors        map[string]string `json:"colors"`
	Fonts         map[string]string `json:"fonts"`
	Formats       map[string]any    `json:"formats"`
}

type officeBrandProfile struct {
	SchemaVersion int `json:"schemaVersion"`
	Assets        []struct {
		Sha256 string `json:"sha256"`
		Role   string `json:"role"`
	} `json:"assets"`
}

type officeProjectTemplate struct {
	TemplateID string `json:"templateId"`
	Format     string `json:"format"`
	Path       string `json:"path"`
	SHA256     string `json:"sha256"`
}

type officeProjectRecord struct {
	RecordID string         `json:"recordId"`
	Data     map[string]any `json:"data"`
}

type officeProjectDeliverable struct {
	DeliverableID           string   `json:"deliverableId"`
	Format                  string   `json:"format"`
	Path                    string   `json:"path"`
	Purpose                 string   `json:"purpose"`
	SourceRefs              []string `json:"sourceRefs"`
	CommunicationChoiceRefs []string `json:"communicationChoiceRefs,omitempty"`
	TemplateID              string   `json:"templateId,omitempty"`
	RecordID                string   `json:"recordId,omitempty"`
	DerivedFrom             string   `json:"derivedFrom,omitempty"`
	RequiredChecks          []string `json:"requiredChecks"`
	BaselineSourceID        string   `json:"baselineSourceId,omitempty"`
	EditScript              string   `json:"editScript,omitempty"`
	EditScriptSHA256        string   `json:"editScriptSha256,omitempty"`
}

type officeProjectDiagram struct {
	Spec       json.RawMessage                 `json:"spec"`
	Placements []officeProjectDiagramPlacement `json:"placements"`
	Export     *officeProjectDiagramExport     `json:"export,omitempty"`
}

type officeProjectDiagramPlacement struct {
	DeliverableID string `json:"deliverableId"`
	TargetPath    string `json:"targetPath"`
	Renderer      string `json:"renderer,omitempty"`
}

type officeProjectDiagramExport struct {
	SVGPath string `json:"svgPath"`
	PDFPath string `json:"pdfPath,omitempty"`
}

type officeProjectDiagramIdentity struct {
	SchemaVersion int                         `json:"schemaVersion"`
	DiagramID     string                      `json:"diagramId"`
	Communication *officeDiagramCommunication `json:"communication,omitempty"`
	Facts         []struct {
		FactID     string  `json:"factId"`
		SourceID   string  `json:"sourceId"`
		Locator    string  `json:"locator"`
		Confidence float64 `json:"confidence"`
	} `json:"facts"`
	Nodes []struct {
		ID    string `json:"id"`
		Label string `json:"label"`
	} `json:"nodes"`
	Edges []struct {
		ID    string `json:"id"`
		Label string `json:"label,omitempty"`
	} `json:"edges"`
}

type officeDiagramCommunication struct {
	IntentID               string `json:"intentId"`
	RepresentationChoiceID string `json:"representationChoiceId"`
	Purpose                string `json:"purpose"`
	Audience               string `json:"audience"`
	DesiredResponse        string `json:"desiredResponse"`
	CoreMessage            string `json:"coreMessage"`
	MaxNodesPerDiagram     int    `json:"maxNodesPerDiagram"`
}

type officeProjectDiagramEvidence struct {
	SchemaVersion                int      `json:"schemaVersion"`
	DiagramID                    string   `json:"diagramId"`
	GroupCount                   int      `json:"groupCount"`
	NodeOverlaps                 []string `json:"nodeOverlaps"`
	TextOverflows                []string `json:"textOverflows"`
	FactBindingsComplete         bool     `json:"factBindingsComplete"`
	StructureComplete            bool     `json:"structureComplete"`
	ConnectorAttachmentsComplete bool     `json:"connectorAttachmentsComplete"`
	TypeSelectionPassed          bool     `json:"typeSelectionPassed"`
	TypeSelectionReason          string   `json:"typeSelectionReason"`
	CommunicationBindingComplete bool     `json:"communicationBindingComplete"`
	CommunicationIntentID        string   `json:"communicationIntentId"`
	RepresentationChoiceID       string   `json:"representationChoiceId"`
	ThemeFingerprint             string   `json:"themeFingerprint"`
	MajorFont                    string   `json:"majorFont"`
	BodyFont                     string   `json:"bodyFont"`
	RequiresSemanticSplit        bool     `json:"requiresSemanticSplit"`
	SuggestedPageCount           int      `json:"suggestedPageCount"`
	EstimatedManualRepairActions int      `json:"estimatedManualRepairActions"`
}

type preparedProjectDiagram struct {
	Definition   officeProjectDiagram
	Identity     officeProjectDiagramIdentity
	SpecPath     string
	EvidencePath string
	SVGPath      string
	PDFPath      string
}

type officeProjectEndpoint struct {
	DeliverableID string `json:"deliverableId"`
	Pattern       string `json:"pattern"`
}

type officeProjectRule struct {
	RuleID    string                  `json:"ruleId"`
	FactID    string                  `json:"factId,omitempty"`
	Kind      string                  `json:"kind"`
	Authority officeProjectEndpoint   `json:"authority"`
	Consumers []officeProjectEndpoint `json:"consumers"`
	Severity  string                  `json:"severity"`
	Rationale string                  `json:"rationale"`
}

type officeAcceptancePolicy struct {
	EditableSourceOpen   bool `json:"editableSourceOpen"`
	PDFRenderReadback    bool `json:"pdfRenderReadback"`
	NoBlankPages         bool `json:"noBlankPages"`
	NoTextClipping       bool `json:"noTextClipping"`
	NoMissingFonts       bool `json:"noMissingFonts"`
	CrossFileConsistency bool `json:"crossFileConsistency"`
}

type officeImportProvenance struct {
	Kind           string `json:"kind"`
	ReceiptPath    string `json:"receiptPath"`
	SkillVersion   string `json:"skillVersion"`
	RuntimeVersion string `json:"runtimeVersion"`
	ImportedAt     string `json:"importedAt"`
}

type officeProjectIssue struct {
	Code          string `json:"code"`
	RuleID        string `json:"ruleId,omitempty"`
	DeliverableID string `json:"deliverableId,omitempty"`
	Message       string `json:"message"`
}

type officeProjectObservation struct {
	DeliverableID string `json:"deliverableId"`
	Pattern       string `json:"pattern"`
	Value         string `json:"value"`
	SHA256        string `json:"sha256"`
}

type officeProjectAcceptanceError struct {
	Operation  string
	ProjectID  string
	Inspection result
}

func (errorValue *officeProjectAcceptanceError) Error() string {
	if errorValue.Operation == "project-check" {
		return "OfficeProject outputs failed independent acceptance"
	}
	return "OfficeProject outputs failed acceptance; no deliverables were committed"
}

var officeProjectIDPattern = regexp.MustCompile(`^[a-z][a-z0-9._-]{0,63}$`)
var officeHexColorPattern = regexp.MustCompile(`^[0-9A-F]{6}$`)

func validOfficeBrandSeed(seed *officeBrandSeed) bool {
	colors := []string{seed.Dark, seed.Light, seed.Primary, seed.Secondary, seed.Accent}
	for _, color := range colors {
		if !officeHexColorPattern.MatchString(color) {
			return false
		}
	}
	fonts := []string{seed.HeadingLatin, seed.HeadingEastAsia, seed.BodyLatin, seed.BodyEastAsia}
	for _, font := range fonts {
		if strings.TrimSpace(font) == "" || len(font) > 120 {
			return false
		}
	}
	if len(seed.TypeScale) > 16 || len(seed.ChartPalette) == 0 || len(seed.ChartPalette) > 16 {
		return false
	}
	seenScale := map[string]bool{}
	for _, value := range seed.TypeScale {
		if strings.TrimSpace(value) == "" || len(value) > 32 || seenScale[value] {
			return false
		}
		seenScale[value] = true
	}
	seenColors := map[string]bool{}
	for _, color := range seed.ChartPalette {
		if !officeHexColorPattern.MatchString(color) || seenColors[color] {
			return false
		}
		seenColors[color] = true
	}
	return true
}

func projectValidateCommand(args []string) error {
	if len(args) != 1 {
		return errors.New(commandUsage("project-validate"))
	}
	project, _, err := readOfficeProject(args[0])
	if err != nil {
		return err
	}
	writeJSON(os.Stdout, result{
		"ok": true, "operation": "project-validate", "projectId": project.ProjectID,
		"sourceCount": len(project.Sources), "factCount": len(project.Facts),
		"templateCount": len(project.Templates), "recordCount": len(project.Records),
		"deliverableCount": len(project.Deliverables), "diagramCount": len(project.Diagrams), "ruleCount": len(project.ConsistencyRules),
	})
	return nil
}

func readOfficeProject(path string) (officeProject, string, error) {
	absolute, err := absoluteExistingFile(path)
	if err != nil {
		return officeProject{}, "", err
	}
	body, err := os.ReadFile(absolute)
	if err != nil {
		return officeProject{}, "", err
	}
	decoder := json.NewDecoder(strings.NewReader(string(body)))
	decoder.DisallowUnknownFields()
	decoder.UseNumber()
	var project officeProject
	if err := decoder.Decode(&project); err != nil {
		return officeProject{}, "", fmt.Errorf("invalid OfficeProject: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return officeProject{}, "", errors.New("invalid OfficeProject: trailing JSON value")
	}
	if err := validateOfficeProject(project); err != nil {
		return officeProject{}, "", err
	}
	return project, absolute, nil
}

func validateOfficeProject(project officeProject) error {
	if project.SchemaVersion != 1 {
		return errors.New("OfficeProject schemaVersion must be 1")
	}
	if !officeProjectIDPattern.MatchString(project.ProjectID) || strings.TrimSpace(project.Title) == "" || strings.TrimSpace(project.Locale) == "" || strings.TrimSpace(project.Revision) == "" {
		return errors.New("OfficeProject identity is incomplete")
	}
	if strings.TrimSpace(project.Goal.Instruction) == "" || len(project.Goal.TargetFormats) == 0 {
		return errors.New("OfficeProject goal is incomplete")
	}
	projectPhase := project.Goal.ProjectPhase
	if projectPhase == "" {
		projectPhase = "delivery"
	}
	if projectPhase != "intake" && projectPhase != "delivery" {
		return errors.New("OfficeProject projectPhase is invalid")
	}
	if project.Goal.DeliveryScenario != "" && project.Goal.DeliveryScenario != "business_review" && project.Goal.DeliveryScenario != "client_bid" && project.Goal.DeliveryScenario != "finance_fundraising" && project.Goal.DeliveryScenario != "custom" {
		return errors.New("OfficeProject deliveryScenario is invalid")
	}
	diagramPolicy := project.Goal.DiagramPolicy
	if diagramPolicy == "" {
		diagramPolicy = "none"
	}
	if diagramPolicy != "none" && diagramPolicy != "auto" && diagramPolicy != "required" {
		return errors.New("OfficeProject diagramPolicy is invalid")
	}
	if diagramPolicy == "none" && (project.Goal.DiagramSpecVersion != nil || len(project.Diagrams) != 0) {
		return errors.New("OfficeProject diagrams require diagramPolicy auto or required")
	}
	if diagramPolicy != "none" && (project.Goal.DiagramSpecVersion == nil || *project.Goal.DiagramSpecVersion != 1) {
		return errors.New("OfficeProject diagrams require diagramSpecVersion 1")
	}
	if diagramPolicy == "required" && len(project.Diagrams) == 0 {
		return errors.New("OfficeProject requires at least one DiagramSpec")
	}
	if project.Goal.QualityEngineVersion != nil && *project.Goal.QualityEngineVersion != 1 {
		return errors.New("OfficeProject qualityEngineVersion must be 1")
	}
	if project.Goal.LivingDocumentVersion != nil && *project.Goal.LivingDocumentVersion != 1 {
		return errors.New("OfficeProject livingDocumentVersion must be 1")
	}
	if project.Goal.EnterpriseMemoryVersion != nil && *project.Goal.EnterpriseMemoryVersion != 1 {
		return errors.New("OfficeProject enterpriseMemoryVersion must be 1")
	}
	if project.Goal.AgentProductionVersion != nil && *project.Goal.AgentProductionVersion != 1 {
		return errors.New("OfficeProject agentProductionVersion must be 1")
	}
	validFormats := map[string]bool{"docx": true, "xlsx": true, "pptx": true, "pdf": true}
	targets := map[string]bool{}
	for _, format := range project.Goal.TargetFormats {
		if !validFormats[format] || targets[format] {
			return fmt.Errorf("invalid or duplicate target format: %s", format)
		}
		targets[format] = true
	}
	sourceIDs := map[string]bool{}
	for _, source := range project.Sources {
		if !officeProjectIDPattern.MatchString(source.SourceID) || sourceIDs[source.SourceID] || !sha256Pattern.MatchString(source.SHA256) || strings.TrimSpace(source.Title) == "" {
			return fmt.Errorf("invalid or duplicate project source: %s", source.SourceID)
		}
		if source.OutputSHA256 != "" && !sha256Pattern.MatchString(source.OutputSHA256) {
			return fmt.Errorf("invalid project source output hash: %s", source.SourceID)
		}
		sourceIDs[source.SourceID] = true
		if source.Role != "" && source.Role != "baseline" && source.Role != "data" && source.Role != "template" && source.Role != "brand_reference" && source.Role != "screenshot" && source.Role != "material" {
			return fmt.Errorf("invalid source role for %s", source.SourceID)
		}
	}
	factIDs := map[string]bool{}
	projectFacts := map[string]officeProjectFact{}
	for _, fact := range project.Facts {
		if !officeProjectIDPattern.MatchString(fact.FactID) || factIDs[fact.FactID] || strings.TrimSpace(fact.Key) == "" || len(fact.Value) == 0 || strings.TrimSpace(fact.Authority) == "" || strings.TrimSpace(fact.Provenance) == "" || fact.Confidence < 0 || fact.Confidence > 1 {
			return fmt.Errorf("invalid or duplicate project fact: %s", fact.FactID)
		}
		if err := validateTypedProjectFact(fact); err != nil {
			return err
		}
		factIDs[fact.FactID] = true
		projectFacts[fact.FactID] = fact
	}
	if (project.AgentProduction == nil) != (project.Goal.AgentProductionVersion == nil) {
		return errors.New("OfficeProject agentProduction and agentProductionVersion 1 must be supplied together")
	}
	if err := validateAgentProduction(project, factIDs); err != nil {
		return err
	}
	communicationChoices, communicationDiagramChoices, err := validateCommunicationIntent(project.CommunicationIntent, factIDs, targets)
	if err != nil {
		return err
	}
	if !officeProjectIDPattern.MatchString(project.Brand.ThemeID) || strings.TrimSpace(project.Brand.Version) == "" || strings.TrimSpace(project.Brand.Definition) == "" {
		return errors.New("OfficeProject brand theme binding is incomplete")
	}
	if (project.Brand.Profile == "") != (project.Brand.ProfileSHA256 == "") || (project.Brand.ProfileSHA256 != "" && !sha256Pattern.MatchString(project.Brand.ProfileSHA256)) {
		return errors.New("OfficeProject brand profile binding is incomplete")
	}
	if project.Brand.SourceRef != "" && project.Brand.Profile == "" {
		return errors.New("OfficeProject brand source requires a local profile binding")
	}
	if project.Brand.SourceRef != "" && !sourceIDs[project.Brand.SourceRef] {
		return errors.New("OfficeProject brand profile references an unknown source")
	}
	if project.Brand.Seed != nil {
		seed := project.Brand.Seed
		if seed.SchemaVersion != 1 || !officeProjectIDPattern.MatchString(seed.SeedID) || !sha256Pattern.MatchString(seed.SourceSHA256) || seed.SourceSHA256 != project.Brand.ProfileSHA256 {
			return errors.New("OfficeProject brand seed identity is invalid")
		}
		if !validOfficeBrandSeed(seed) {
			return errors.New("OfficeProject brand seed tokens are invalid")
		}
	}
	templateIDs := map[string]officeProjectTemplate{}
	for _, template := range project.Templates {
		if !officeProjectIDPattern.MatchString(template.TemplateID) || templateIDs[template.TemplateID].TemplateID != "" || !validFormats[template.Format] || template.Format == "pdf" || !sha256Pattern.MatchString(template.SHA256) || strings.TrimSpace(template.Path) == "" {
			return fmt.Errorf("invalid or duplicate project template: %s", template.TemplateID)
		}
		templateIDs[template.TemplateID] = template
	}
	recordIDs := map[string]bool{}
	for _, record := range project.Records {
		if !officeProjectIDPattern.MatchString(record.RecordID) || recordIDs[record.RecordID] || record.Data == nil {
			return fmt.Errorf("invalid or duplicate project record: %s", record.RecordID)
		}
		recordIDs[record.RecordID] = true
	}
	if len(project.Deliverables) == 0 {
		return errors.New("OfficeProject requires at least one deliverable")
	}
	deliverables := map[string]officeProjectDeliverable{}
	outputNames := map[string]bool{}
	communicationRoleCoverage := map[string]bool{}
	for _, item := range project.Deliverables {
		if !officeProjectIDPattern.MatchString(item.DeliverableID) || deliverables[item.DeliverableID].DeliverableID != "" || !validFormats[item.Format] || strings.ToLower(filepath.Ext(item.Path)) != "."+item.Format || strings.TrimSpace(item.Purpose) == "" || len(item.RequiredChecks) == 0 {
			return fmt.Errorf("invalid or duplicate deliverable: %s", item.DeliverableID)
		}
		if !targets[item.Format] {
			return fmt.Errorf("deliverable format was not requested: %s", item.Format)
		}
		outputName := strings.ToLower(filepath.Base(item.Path))
		if outputNames[outputName] {
			return fmt.Errorf("deliverable output filename is duplicated: %s", item.Path)
		}
		outputNames[outputName] = true
		if item.TemplateID != "" {
			template, found := templateIDs[item.TemplateID]
			if !found || template.Format != item.Format {
				return fmt.Errorf("deliverable %s has an invalid template binding", item.DeliverableID)
			}
		}
		if item.Format != "pdf" {
			if item.BaselineSourceID != "" {
				if !sourceIDs[item.BaselineSourceID] || strings.TrimSpace(item.EditScript) == "" {
					return fmt.Errorf("deliverable %s has an invalid baseline edit binding", item.DeliverableID)
				}
				if (project.QualityPolicy != nil || project.LivingDocument != nil) && !sha256Pattern.MatchString(item.EditScriptSHA256) {
					return fmt.Errorf("deliverable %s requires editScriptSha256 for quality or living-document execution", item.DeliverableID)
				}
				if !slices.Contains(item.SourceRefs, item.BaselineSourceID) {
					return fmt.Errorf("deliverable %s baseline must also appear in sourceRefs", item.DeliverableID)
				}
				if item.TemplateID != "" {
					return fmt.Errorf("deliverable %s cannot use both a template and baseline edit", item.DeliverableID)
				}
			} else if item.TemplateID == "" && projectPhase != "intake" {
				return fmt.Errorf("editable deliverable %s requires a template or baseline edit", item.DeliverableID)
			}
		} else if item.BaselineSourceID != "" || item.EditScript != "" || item.EditScriptSHA256 != "" {
			return fmt.Errorf("PDF deliverable %s cannot use baseline edit fields", item.DeliverableID)
		}
		if item.RecordID != "" && !recordIDs[item.RecordID] {
			return fmt.Errorf("deliverable %s has an unknown recordId", item.DeliverableID)
		}
		for _, source := range item.SourceRefs {
			if !sourceIDs[source] {
				return fmt.Errorf("deliverable %s references an unknown source", item.DeliverableID)
			}
		}
		if project.CommunicationIntent == nil {
			if item.CommunicationChoiceRefs != nil {
				return fmt.Errorf("deliverable %s has CommunicationIntent roles but the OfficeProject does not", item.DeliverableID)
			}
		} else {
			if item.CommunicationChoiceRefs == nil {
				return fmt.Errorf("deliverable %s omitted its CommunicationIntent role binding", item.DeliverableID)
			}
			seenChoices := map[string]bool{}
			for _, choiceID := range item.CommunicationChoiceRefs {
				choice, found := communicationChoices[choiceID]
				if !found || choice.Representation == "diagram" || !slices.Contains(choice.TargetFormats, item.Format) || seenChoices[choiceID] {
					return fmt.Errorf("deliverable %s has an invalid CommunicationIntent role binding", item.DeliverableID)
				}
				seenChoices[choiceID] = true
				communicationRoleCoverage[choiceID+"\x00"+item.Format] = true
			}
		}
		deliverables[item.DeliverableID] = item
	}
	for choiceID, choice := range communicationChoices {
		if choice.Representation == "diagram" {
			continue
		}
		for _, format := range choice.TargetFormats {
			if !communicationRoleCoverage[choiceID+"\x00"+format] {
				return errors.New("OfficeProject does not implement every non-diagram CommunicationIntent representation")
			}
		}
	}
	diagramIDs := map[string]bool{}
	communicationDiagramCoverage := map[string]bool{}
	diagramOutputs := map[string]bool{}
	for index, diagram := range project.Diagrams {
		identity, err := readDiagramIdentity(diagram.Spec)
		if err != nil || identity.SchemaVersion != 1 || !officeProjectIDPattern.MatchString(identity.DiagramID) || diagramIDs[identity.DiagramID] {
			return fmt.Errorf("invalid or duplicate DiagramSpec at index %d", index)
		}
		diagramIDs[identity.DiagramID] = true
		var communicationChoice officeRepresentationChoice
		if project.CommunicationIntent == nil {
			if identity.Communication != nil {
				return fmt.Errorf("DiagramSpec %s has CommunicationIntent metadata but the OfficeProject does not", identity.DiagramID)
			}
		} else {
			choice, found := communicationDiagramChoices[identity.DiagramID]
			communicationChoice = choice
			communication := identity.Communication
			if !found || communication == nil || communication.IntentID != project.CommunicationIntent.IntentID ||
				communication.RepresentationChoiceID != choice.ChoiceID || communication.Purpose != choice.Purpose ||
				communication.Audience != project.CommunicationIntent.Audience.Primary ||
				communication.DesiredResponse != project.CommunicationIntent.DecisionGoal.Statement ||
				communication.CoreMessage != project.CommunicationIntent.CoreMessage ||
				communication.MaxNodesPerDiagram != project.CommunicationIntent.DensityBudget.MaxNodesPerDiagram ||
				len(identity.Nodes) > communication.MaxNodesPerDiagram {
				return fmt.Errorf("DiagramSpec %s has an invalid CommunicationIntent binding", identity.DiagramID)
			}
			communicationDiagramCoverage[identity.DiagramID] = true
		}
		for _, fact := range identity.Facts {
			projectFact, found := projectFacts[fact.FactID]
			expectedSourceID := strings.SplitN(projectFact.Provenance, ":", 2)[0]
			if !found || !sourceIDs[fact.SourceID] || fact.SourceID != expectedSourceID || fact.Locator != projectFact.Authority || fact.Confidence > projectFact.Confidence {
				return fmt.Errorf("DiagramSpec %s has an invalid project fact binding: %s", identity.DiagramID, fact.FactID)
			}
		}
		if len(diagram.Placements) == 0 && diagram.Export == nil {
			return fmt.Errorf("DiagramSpec %s has no native placement or SVG export", identity.DiagramID)
		}
		placements := map[string]bool{}
		communicationFormats := map[string]bool{}
		for _, placement := range diagram.Placements {
			target := deliverables[placement.DeliverableID]
			renderer := placement.Renderer
			if renderer == "" {
				renderer = "shapes"
			}
			key := placement.DeliverableID + "\x00" + placement.TargetPath
			if target.DeliverableID == "" || placements[key] {
				return fmt.Errorf("DiagramSpec %s has an invalid or duplicate placement", identity.DiagramID)
			}
			if renderer != "shapes" && renderer != "smartart" {
				return fmt.Errorf("DiagramSpec %s placement renderer must be shapes or smartart", identity.DiagramID)
			}
			if (placement.TargetPath == "/body" && target.Format != "docx") || (isSlideTarget(placement.TargetPath) && target.Format != "pptx") {
				return fmt.Errorf("DiagramSpec %s placement does not match the target format", identity.DiagramID)
			}
			if placement.TargetPath != "/body" && !isSlideTarget(placement.TargetPath) {
				return fmt.Errorf("DiagramSpec %s targetPath must be /body or /slide[N]", identity.DiagramID)
			}
			placements[key] = true
			communicationFormats[target.Format] = true
		}
		if diagram.Export != nil {
			for _, output := range []struct{ path, extension string }{{diagram.Export.SVGPath, ".svg"}, {diagram.Export.PDFPath, ".pdf"}} {
				if output.path == "" {
					continue
				}
				name := strings.ToLower(filepath.Base(output.path))
				if filepath.Base(output.path) != output.path || strings.ToLower(filepath.Ext(output.path)) != output.extension || diagramOutputs[name] || outputNames[name] {
					return fmt.Errorf("DiagramSpec %s has an invalid or duplicate export path", identity.DiagramID)
				}
				diagramOutputs[name] = true
			}
			if diagram.Export.PDFPath != "" {
				communicationFormats["pdf"] = true
			}
		}
		if project.CommunicationIntent != nil {
			if len(communicationFormats) != len(communicationChoice.TargetFormats) {
				return fmt.Errorf("DiagramSpec %s target formats do not match CommunicationIntent", identity.DiagramID)
			}
			for _, format := range communicationChoice.TargetFormats {
				if !communicationFormats[format] {
					return fmt.Errorf("DiagramSpec %s target formats do not match CommunicationIntent", identity.DiagramID)
				}
			}
		}
	}
	if len(communicationDiagramCoverage) != len(communicationDiagramChoices) {
		return errors.New("OfficeProject does not implement every diagram selected by CommunicationIntent")
	}
	if len(project.ExecutionOrder) != len(deliverables) {
		return errors.New("executionOrder must contain every deliverable exactly once")
	}
	seenOrder := map[string]bool{}
	for _, id := range project.ExecutionOrder {
		if deliverables[id].DeliverableID == "" || seenOrder[id] {
			return errors.New("executionOrder must contain every deliverable exactly once")
		}
		seenOrder[id] = true
	}
	for _, item := range project.Deliverables {
		if item.Format == "pdf" {
			source := deliverables[item.DerivedFrom]
			if source.DeliverableID == "" || source.Format == "pdf" {
				return fmt.Errorf("PDF deliverable %s must derive from an editable deliverable", item.DeliverableID)
			}
		} else if item.DerivedFrom != "" {
			return fmt.Errorf("only PDF deliverables may use derivedFrom: %s", item.DeliverableID)
		}
	}
	ruleIDs := map[string]bool{}
	for _, rule := range project.ConsistencyRules {
		if !officeProjectIDPattern.MatchString(rule.RuleID) || ruleIDs[rule.RuleID] || len(rule.Consumers) == 0 || (rule.Severity != "error" && rule.Severity != "warning") {
			return fmt.Errorf("invalid or duplicate consistency rule: %s", rule.RuleID)
		}
		if rule.FactID != "" && !factIDs[rule.FactID] {
			return fmt.Errorf("consistency rule %s references an unknown fact", rule.RuleID)
		}
		if err := validateProjectEndpoint(rule.Authority, deliverables); err != nil {
			return fmt.Errorf("rule %s authority: %w", rule.RuleID, err)
		}
		for _, endpoint := range rule.Consumers {
			if err := validateProjectEndpoint(endpoint, deliverables); err != nil {
				return fmt.Errorf("rule %s consumer: %w", rule.RuleID, err)
			}
		}
		if _, err := consistencyValuesEqual(rule.Kind, json.RawMessage(`"x"`), json.RawMessage(`"x"`)); err != nil && rule.Kind != "numeric" && rule.Kind != "percentage" && rule.Kind != "currency" {
			return fmt.Errorf("rule %s: %w", rule.RuleID, err)
		}
		ruleIDs[rule.RuleID] = true
	}
	if project.Goal.NeedsCrossFileConsistency && len(project.ConsistencyRules) == 0 {
		return errors.New("OfficeProject requires cross-file consistency rules")
	}
	if err := validateOfficeProjectExtensions(project, sourceIDs, factIDs, deliverables, diagramIDs, communicationChoices); err != nil {
		return err
	}
	return nil
}

func validateTypedProjectFact(fact officeProjectFact) error {
	if fact.ValueType == "" {
		return nil
	}
	validTypes := map[string]bool{
		"string": true, "number": true, "percentage": true, "currency": true,
		"date": true, "boolean": true,
	}
	if !validTypes[fact.ValueType] {
		return fmt.Errorf("project fact %s has invalid valueType: %s", fact.FactID, fact.ValueType)
	}
	if strings.TrimSpace(fact.Display) == "" {
		return fmt.Errorf("typed project fact %s requires a non-empty display value", fact.FactID)
	}
	var value any
	decoder := json.NewDecoder(bytes.NewReader(fact.Value))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return fmt.Errorf("typed project fact %s has invalid JSON value", fact.FactID)
	}
	switch fact.ValueType {
	case "number", "percentage", "currency":
		if _, ok := value.(json.Number); !ok {
			return fmt.Errorf("typed project fact %s requires a numeric raw value", fact.FactID)
		}
		if fact.ValueType == "percentage" && fact.Unit != "%" {
			return fmt.Errorf("percentage project fact %s requires unit %%", fact.FactID)
		}
	case "string", "date":
		if _, ok := value.(string); !ok {
			return fmt.Errorf("typed project fact %s requires a string raw value", fact.FactID)
		}
	case "boolean":
		if _, ok := value.(bool); !ok {
			return fmt.Errorf("typed project fact %s requires a boolean raw value", fact.FactID)
		}
	}
	return nil
}

func validateCommunicationIntent(intent *officeCommunicationIntent, factIDs, targetFormats map[string]bool) (map[string]officeRepresentationChoice, map[string]officeRepresentationChoice, error) {
	choices := map[string]officeRepresentationChoice{}
	diagramChoices := map[string]officeRepresentationChoice{}
	if intent == nil {
		return choices, diagramChoices, nil
	}
	if intent.SchemaVersion != 1 || !officeProjectIDPattern.MatchString(intent.IntentID) || strings.TrimSpace(intent.Audience.Primary) == "" ||
		strings.TrimSpace(intent.Audience.ProfessionalLevel) == "" || strings.TrimSpace(intent.Audience.ReadingScenario) == "" ||
		strings.TrimSpace(intent.DecisionGoal.Statement) == "" || strings.TrimSpace(intent.CoreMessage) == "" {
		return nil, nil, errors.New("OfficeProject CommunicationIntent identity is incomplete")
	}
	if intent.DecisionGoal.Mode != "understand" && intent.DecisionGoal.Mode != "approve" && intent.DecisionGoal.Mode != "choose" && intent.DecisionGoal.Mode != "execute" {
		return nil, nil, errors.New("CommunicationIntent decisionGoal mode is invalid")
	}
	if intent.DensityBudget.MaxNodesPerDiagram < 3 || intent.DensityBudget.MaxNodesPerDiagram > 24 ||
		(intent.DensityBudget.MaxPages != nil && (*intent.DensityBudget.MaxPages < 1 || *intent.DensityBudget.MaxPages > 500)) {
		return nil, nil, errors.New("CommunicationIntent density budget is invalid")
	}
	if intent.DensityBudget.BodyDensity != "concise" && intent.DensityBudget.BodyDensity != "balanced" && intent.DensityBudget.BodyDensity != "detailed" {
		return nil, nil, errors.New("CommunicationIntent body density is invalid")
	}
	if intent.DensityBudget.OverflowStrategy != "split" && intent.DensityBudget.OverflowStrategy != "appendix" && intent.DensityBudget.OverflowStrategy != "split_then_appendix" {
		return nil, nil, errors.New("CommunicationIntent overflow strategy is invalid")
	}
	if intent.ActionContract == nil || intent.HumanReviewPoints == nil {
		return nil, nil, errors.New("CommunicationIntent actionContract and humanReviewPoints must be explicitly supplied")
	}
	if intent.DecisionGoal.Mode != "understand" && len(intent.ActionContract) == 0 {
		return nil, nil, errors.New("CommunicationIntent approval, choice or execution goal requires at least one action with owner, timeframe and acceptance criteria")
	}
	evidence := map[string]bool{}
	for _, factID := range intent.EvidenceRefs {
		if !factIDs[factID] || evidence[factID] {
			return nil, nil, fmt.Errorf("CommunicationIntent has an invalid or duplicate evidenceRef: %s", factID)
		}
		evidence[factID] = true
	}
	classified := map[string]bool{}
	for _, tier := range [][]string{intent.InformationPriority.Core, intent.InformationPriority.Supporting, intent.InformationPriority.Appendix} {
		for _, factID := range tier {
			if !evidence[factID] || classified[factID] {
				return nil, nil, fmt.Errorf("CommunicationIntent informationPriority is not a unique evidence classification: %s", factID)
			}
			classified[factID] = true
		}
	}
	if len(classified) != len(evidence) {
		return nil, nil, errors.New("CommunicationIntent informationPriority must classify every evidenceRef")
	}
	choiceIDs := map[string]bool{}
	for _, choice := range intent.RepresentationChoices {
		if !officeProjectIDPattern.MatchString(choice.ChoiceID) || choiceIDs[choice.ChoiceID] || strings.TrimSpace(choice.Purpose) == "" || strings.TrimSpace(choice.Rationale) == "" {
			return nil, nil, fmt.Errorf("CommunicationIntent has an invalid or duplicate representation choice: %s", choice.ChoiceID)
		}
		choiceIDs[choice.ChoiceID] = true
		if choice.Representation != "body" && choice.Representation != "table" && choice.Representation != "chart" && choice.Representation != "diagram" {
			return nil, nil, fmt.Errorf("CommunicationIntent representation is invalid: %s", choice.Representation)
		}
		if choice.InformationTier != "core" && choice.InformationTier != "supporting" && choice.InformationTier != "appendix" {
			return nil, nil, fmt.Errorf("CommunicationIntent information tier is invalid: %s", choice.InformationTier)
		}
		if len(choice.TargetFormats) == 0 {
			return nil, nil, fmt.Errorf("CommunicationIntent representation choice %s has no target format", choice.ChoiceID)
		}
		seenFormats := map[string]bool{}
		for _, format := range choice.TargetFormats {
			if !targetFormats[format] || seenFormats[format] {
				return nil, nil, fmt.Errorf("CommunicationIntent representation choice %s has an invalid target format", choice.ChoiceID)
			}
			seenFormats[format] = true
		}
		if err := validateCommunicationFactRefs(choice.FactRefs, evidence, "representation choice "+choice.ChoiceID); err != nil {
			return nil, nil, err
		}
		var tierFacts []string
		switch choice.InformationTier {
		case "core":
			tierFacts = intent.InformationPriority.Core
		case "supporting":
			tierFacts = intent.InformationPriority.Supporting
		case "appendix":
			tierFacts = intent.InformationPriority.Appendix
		}
		for _, factID := range choice.FactRefs {
			if !slices.Contains(tierFacts, factID) {
				return nil, nil, fmt.Errorf("CommunicationIntent representation choice %s factRefs do not match informationTier", choice.ChoiceID)
			}
		}
		if choice.Representation == "diagram" {
			if slices.Contains(choice.TargetFormats, "xlsx") {
				return nil, nil, fmt.Errorf("CommunicationIntent diagram choice %s cannot target XLSX", choice.ChoiceID)
			}
			if !officeProjectIDPattern.MatchString(choice.DiagramID) || diagramChoices[choice.DiagramID].ChoiceID != "" {
				return nil, nil, fmt.Errorf("CommunicationIntent diagram choice %s has an invalid or duplicate diagramId", choice.ChoiceID)
			}
			diagramChoices[choice.DiagramID] = choice
		} else if choice.DiagramID != "" {
			return nil, nil, fmt.Errorf("CommunicationIntent non-diagram choice %s cannot declare diagramId", choice.ChoiceID)
		} else if len(choice.TargetFormats) == 1 && choice.TargetFormats[0] == "pdf" {
			return nil, nil, fmt.Errorf("CommunicationIntent non-diagram choice %s cannot be PDF-only", choice.ChoiceID)
		}
		choices[choice.ChoiceID] = choice
	}
	if len(intent.RepresentationChoices) == 0 {
		return nil, nil, errors.New("CommunicationIntent requires at least one representation choice")
	}
	actionIDs := map[string]bool{}
	for _, action := range intent.ActionContract {
		if !officeProjectIDPattern.MatchString(action.ActionID) || actionIDs[action.ActionID] || strings.TrimSpace(action.Action) == "" || strings.TrimSpace(action.Owner) == "" || strings.TrimSpace(action.Timeframe) == "" || strings.TrimSpace(action.AcceptanceCriteria) == "" {
			return nil, nil, fmt.Errorf("CommunicationIntent has an invalid or duplicate action: %s", action.ActionID)
		}
		actionIDs[action.ActionID] = true
		for label, values := range map[string][]string{"milestones": action.Milestones, "resources": action.Resources, "dependencies": action.Dependencies} {
			seen := map[string]bool{}
			for _, value := range values {
				value = strings.TrimSpace(value)
				if value == "" || seen[value] {
					return nil, nil, fmt.Errorf("CommunicationIntent action %s has invalid %s", action.ActionID, label)
				}
				seen[value] = true
			}
		}
		if err := validateCommunicationFactRefs(action.FactRefs, evidence, "action "+action.ActionID); err != nil {
			return nil, nil, err
		}
	}
	reviewIDs := map[string]bool{}
	for _, review := range intent.HumanReviewPoints {
		if !officeProjectIDPattern.MatchString(review.ReviewID) || reviewIDs[review.ReviewID] || strings.TrimSpace(review.Question) == "" || strings.TrimSpace(review.Rationale) == "" {
			return nil, nil, fmt.Errorf("CommunicationIntent has an invalid or duplicate human review point: %s", review.ReviewID)
		}
		reviewIDs[review.ReviewID] = true
		if err := validateCommunicationFactRefs(review.FactRefs, evidence, "human review "+review.ReviewID); err != nil {
			return nil, nil, err
		}
	}
	if intent.VisualDirection != nil {
		if err := validateVisualDirection(*intent.VisualDirection, targetFormats); err != nil {
			return nil, nil, err
		}
	}
	return choices, diagramChoices, nil
}

func validateVisualDirection(direction officeVisualDirection, targetFormats map[string]bool) error {
	if strings.TrimSpace(direction.Objective) == "" || len(direction.Tone) == 0 || strings.TrimSpace(direction.Hierarchy) == "" || strings.TrimSpace(direction.CompositionGuidance) == "" || strings.TrimSpace(direction.ImageryPolicy) == "" || direction.Constraints == nil || direction.Exclusions == nil || direction.AssumedDefaults == nil {
		return errors.New("CommunicationIntent visualDirection is incomplete")
	}
	for label, values := range map[string][]string{"tone": direction.Tone, "exclusions": direction.Exclusions, "assumedDefaults": direction.AssumedDefaults} {
		seen := map[string]bool{}
		for _, value := range values {
			if strings.TrimSpace(value) == "" || seen[value] {
				return fmt.Errorf("CommunicationIntent visualDirection has an invalid or duplicate %s value", label)
			}
			seen[value] = true
		}
	}
	constraintIDs := map[string]bool{}
	validSources := map[string]bool{"user": true, "brand": true, "content": true, "accessibility": true, "delivery": true}
	validPriorities := map[string]bool{"required": true, "preferred": true}
	for _, constraint := range direction.Constraints {
		if !officeProjectIDPattern.MatchString(constraint.ConstraintID) || constraintIDs[constraint.ConstraintID] || strings.TrimSpace(constraint.Statement) == "" || !validSources[constraint.Source] || !validPriorities[constraint.Priority] || len(constraint.TargetFormats) == 0 {
			return fmt.Errorf("CommunicationIntent visualDirection has an invalid or duplicate constraint: %s", constraint.ConstraintID)
		}
		constraintIDs[constraint.ConstraintID] = true
		seenFormats := map[string]bool{}
		for _, format := range constraint.TargetFormats {
			if !targetFormats[format] || seenFormats[format] {
				return fmt.Errorf("CommunicationIntent visual constraint %s has an invalid target format", constraint.ConstraintID)
			}
			seenFormats[format] = true
		}
	}
	return nil
}

func validateCommunicationFactRefs(refs []string, evidence map[string]bool, owner string) error {
	seen := map[string]bool{}
	for _, factID := range refs {
		if !evidence[factID] || seen[factID] {
			return fmt.Errorf("CommunicationIntent %s has an invalid or duplicate factRef: %s", owner, factID)
		}
		seen[factID] = true
	}
	return nil
}

func validateProjectEndpoint(endpoint officeProjectEndpoint, deliverables map[string]officeProjectDeliverable) error {
	if deliverables[endpoint.DeliverableID].DeliverableID == "" || strings.TrimSpace(endpoint.Pattern) == "" {
		return errors.New("endpoint references an unknown deliverable or empty pattern")
	}
	pattern, err := regexp.Compile(endpoint.Pattern)
	if err != nil {
		return fmt.Errorf("invalid extraction pattern: %w", err)
	}
	if pattern.NumSubexp() > 1 {
		return errors.New("extraction pattern may contain at most one capture group")
	}
	return nil
}

func readDiagramIdentity(spec json.RawMessage) (officeProjectDiagramIdentity, error) {
	if len(spec) == 0 {
		return officeProjectDiagramIdentity{}, errors.New("DiagramSpec is empty")
	}
	var identity officeProjectDiagramIdentity
	if err := json.Unmarshal(spec, &identity); err != nil {
		return officeProjectDiagramIdentity{}, fmt.Errorf("invalid DiagramSpec JSON: %w", err)
	}
	return identity, nil
}

func isSlideTarget(value string) bool {
	matched, _ := regexp.MatchString(`^/slide\[[1-9][0-9]{0,3}\]$`, value)
	return matched
}

func projectHasDiagramPDF(project officeProject) bool {
	for _, diagram := range project.Diagrams {
		if diagram.Export != nil && diagram.Export.PDFPath != "" {
			return true
		}
	}
	return false
}

func documentContainsDiagramEvidence(path, diagramID string, factIDs []string, requireAttachments bool, expectedEdges int) (bool, error) {
	archive, err := zip.OpenReader(path)
	if err != nil {
		return false, err
	}
	defer archive.Close()
	foundID := false
	foundFacts := map[string]bool{}
	startConnections := 0
	endConnections := 0
	for _, entry := range archive.File {
		if !strings.HasSuffix(strings.ToLower(entry.Name), ".xml") {
			continue
		}
		reader, err := entry.Open()
		if err != nil {
			return false, err
		}
		body, readErr := io.ReadAll(io.LimitReader(reader, 32*1024*1024))
		closeErr := reader.Close()
		if readErr != nil {
			return false, readErr
		}
		if closeErr != nil {
			return false, closeErr
		}
		if bytes.Contains(body, []byte("DiagramId:"+diagramID)) {
			foundID = true
		}
		if bytes.Contains(body, []byte("DiagramFactRefs:")) {
			for _, factID := range factIDs {
				if bytes.Contains(body, []byte(factID)) {
					foundFacts[factID] = true
				}
			}
		}
		startConnections += bytes.Count(body, []byte(":stCxn"))
		endConnections += bytes.Count(body, []byte(":endCxn"))
	}
	if !foundID {
		return false, nil
	}
	for _, factID := range factIDs {
		if !foundFacts[factID] {
			return false, nil
		}
	}
	if requireAttachments && expectedEdges > 0 && (startConnections < expectedEdges || endConnections < expectedEdges) {
		return false, nil
	}
	return true, nil
}

func prepareProjectDiagrams(project officeProject, stage, themePath, officecli, browser string) ([]preparedProjectDiagram, error) {
	if len(project.Diagrams) == 0 {
		return nil, nil
	}
	specDir := filepath.Join(stage, ".diagram-specs")
	evidenceDir := filepath.Join(stage, ".diagram-evidence")
	hiddenSVGDir := filepath.Join(stage, ".diagram-layout")
	for _, dir := range []string{specDir, evidenceDir, hiddenSVGDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
	}
	prepared := make([]preparedProjectDiagram, 0, len(project.Diagrams))
	for _, definition := range project.Diagrams {
		identity, err := readDiagramIdentity(definition.Spec)
		if err != nil {
			return nil, err
		}
		specPath := filepath.Join(specDir, identity.DiagramID+".json")
		if err := os.WriteFile(specPath, definition.Spec, 0o600); err != nil {
			return nil, err
		}
		evidencePath := filepath.Join(evidenceDir, identity.DiagramID+".json")
		svgPath := filepath.Join(hiddenSVGDir, identity.DiagramID+".svg")
		pdfPath := ""
		if definition.Export != nil {
			svgPath = filepath.Join(stage, filepath.Base(definition.Export.SVGPath))
			if definition.Export.PDFPath != "" {
				pdfPath = filepath.Join(stage, filepath.Base(definition.Export.PDFPath))
			}
		}
		call := []string{"diagram", specPath, "--out", svgPath, "--theme", themePath, "--evidence-out", evidencePath, "--json"}
		if output, err := commandCombinedOutput(officecli, call...); err != nil {
			return nil, fmt.Errorf("render DiagramSpec %s: %s", identity.DiagramID, strings.TrimSpace(output))
		}
		body, err := os.ReadFile(evidencePath)
		if err != nil {
			return nil, err
		}
		var evidence officeProjectDiagramEvidence
		evidenceErr := json.Unmarshal(body, &evidence)
		communicationInvalid := identity.Communication != nil && (!evidence.CommunicationBindingComplete ||
			evidence.CommunicationIntentID != identity.Communication.IntentID ||
			evidence.RepresentationChoiceID != identity.Communication.RepresentationChoiceID)
		if evidenceErr != nil || evidence.SchemaVersion != 1 || evidence.DiagramID != identity.DiagramID ||
			!evidence.FactBindingsComplete || !evidence.StructureComplete || !evidence.ConnectorAttachmentsComplete ||
			!evidence.TypeSelectionPassed || evidence.RequiresSemanticSplit || evidence.EstimatedManualRepairActions != 0 ||
			evidence.GroupCount != 1 || len(evidence.NodeOverlaps) != 0 || len(evidence.TextOverflows) != 0 || evidence.ThemeFingerprint == "" ||
			evidence.MajorFont == "" || evidence.BodyFont == "" || communicationInvalid {
			return nil, fmt.Errorf("DiagramSpec %s failed deterministic layout or fact-binding acceptance", identity.DiagramID)
		}
		if pdfPath != "" {
			if _, _, err := renderSVGToPDFFile(svgPath, pdfPath, browser, false); err != nil {
				return nil, fmt.Errorf("render DiagramSpec PDF %s: %w", identity.DiagramID, err)
			}
		}
		prepared = append(prepared, preparedProjectDiagram{Definition: definition, Identity: identity, SpecPath: specPath, EvidencePath: evidencePath, SVGPath: svgPath, PDFPath: pdfPath})
	}
	return prepared, nil
}

func applyProjectDiagrams(targetID, targetPath, themePath, officecli string, diagrams []preparedProjectDiagram) error {
	for _, diagram := range diagrams {
		for _, placement := range diagram.Definition.Placements {
			if placement.DeliverableID != targetID {
				continue
			}
			// DiagramSpec IDs are stable living-document identities. Replace the
			// previous native representation before inserting the revised one;
			// appending a second group produces overlapping text and connectors even
			// though both OOXML fragments are individually valid.
			if err := removeExistingProjectDiagram(targetPath, placement.TargetPath, diagram.Identity.DiagramID, officecli); err != nil {
				return fmt.Errorf("replace DiagramSpec %s in %s: %w", diagram.Identity.DiagramID, targetID, err)
			}
			args := []string{"add", targetPath, placement.TargetPath, "--type", "diagram", "--prop", "spec=" + diagram.SpecPath, "--prop", "themeFile=" + themePath, "--json"}
			if placement.Renderer == "smartart" {
				args = append(args, "--prop", "render=smartart")
			}
			if output, err := commandCombinedOutput(officecli, args...); err != nil {
				return fmt.Errorf("insert DiagramSpec %s into %s: %s", diagram.Identity.DiagramID, targetID, strings.TrimSpace(output))
			}
		}
	}
	return nil
}

// prepareProjectPDFSource keeps the editable DOCX on the native Shape+Connector
// path while making the derived PDF deterministic across Microsoft Office, WPS
// and LibreOffice. The latter two do not reliably render grouped Word connector
// shapes: valid OOXML can appear as hollow rectangles or displaced diamond text.
// A temporary export-only copy replaces each project DiagramSpec group with the
// already accepted SVG generated from that same spec and theme. The source file
// and its native editing model are never modified.
func prepareProjectPDFSource(sourceID, pdfID, sourcePath, stage, officecli string, diagrams []preparedProjectDiagram) (string, error) {
	if strings.ToLower(filepath.Ext(sourcePath)) != ".docx" {
		return sourcePath, nil
	}
	replacements := []preparedProjectDiagram{}
	for _, diagram := range diagrams {
		for _, placement := range diagram.Definition.Placements {
			if placement.DeliverableID == sourceID && placement.TargetPath == "/body" {
				replacements = append(replacements, diagram)
				break
			}
		}
	}
	if len(replacements) == 0 {
		return sourcePath, nil
	}
	renderSource := filepath.Join(stage, "."+pdfID+".render-source.docx")
	if err := copyFile(sourcePath, renderSource); err != nil {
		return "", fmt.Errorf("prepare PDF render source: %w", err)
	}
	for _, diagram := range replacements {
		if err := removeExistingProjectDiagram(renderSource, "/body", diagram.Identity.DiagramID, officecli); err != nil {
			return "", fmt.Errorf("prepare DiagramSpec %s for PDF: %w", diagram.Identity.DiagramID, err)
		}
		factIDs := make([]string, 0, len(diagram.Identity.Facts))
		for _, fact := range diagram.Identity.Facts {
			factIDs = append(factIDs, fact.FactID)
		}
		alt := "DiagramId:" + diagram.Identity.DiagramID
		if len(factIDs) > 0 {
			alt += ";DiagramFactRefs:" + strings.Join(factIDs, ",")
		}
		args := []string{"add", renderSource, "/body", "--type", "picture",
			"--prop", "src=" + diagram.SVGPath, "--prop", "width=16cm", "--prop", "alt=" + alt, "--json"}
		if output, err := commandCombinedOutput(officecli, args...); err != nil {
			return "", fmt.Errorf("insert DiagramSpec %s PDF representation: %s", diagram.Identity.DiagramID, strings.TrimSpace(output))
		}
	}
	if output, err := commandCombinedOutput(officecli, "close", renderSource, "--json"); err != nil {
		return "", fmt.Errorf("flush PDF render source: %s", strings.TrimSpace(output))
	}
	return renderSource, nil
}

func removeExistingProjectDiagram(targetPath, placementPath, diagramID, officecli string) error {
	output, err := commandCombinedOutput(officecli, "get", targetPath, placementPath, "--depth", "4", "--json")
	if err != nil {
		return fmt.Errorf("inspect existing native diagram: %s", strings.TrimSpace(output))
	}
	var envelope any
	if err := json.Unmarshal([]byte(output), &envelope); err != nil {
		return fmt.Errorf("parse existing native diagram receipt: %w", err)
	}
	for _, path := range diagramRemovalPaths(envelope, "DiagramId:"+diagramID) {
		if removeOutput, removeErr := commandCombinedOutput(officecli, "remove", targetPath, path, "--json"); removeErr != nil {
			return fmt.Errorf("remove existing native diagram at %s: %s", path, strings.TrimSpace(removeOutput))
		}
	}
	return nil
}

func diagramRemovalPaths(value any, marker string) []string {
	paths := map[string]bool{}
	var visit func(any, string)
	visit = func(current any, containingGroup string) {
		switch typed := current.(type) {
		case map[string]any:
			path, _ := typed["path"].(string)
			nextGroup := containingGroup
			if kind, _ := typed["type"].(string); kind == "group" && path != "" {
				nextGroup = path
			}
			encoded, _ := json.Marshal(typed["format"])
			text, _ := typed["text"].(string)
			if strings.Contains(string(encoded), marker) || strings.Contains(text, marker) {
				if nextGroup != "" {
					paths[nextGroup] = true
				} else if path != "" {
					paths[path] = true
				}
			}
			for _, child := range typed {
				visit(child, nextGroup)
			}
		case []any:
			for _, child := range typed {
				visit(child, containingGroup)
			}
		}
	}
	visit(value, "")
	result := make([]string, 0, len(paths))
	for path := range paths {
		result = append(result, path)
	}
	sort.Slice(result, func(i, j int) bool {
		if len(result[i]) == len(result[j]) {
			return result[i] > result[j]
		}
		return len(result[i]) > len(result[j])
	})
	return result
}

func inspectProjectDiagrams(project officeProject, projectDir, themePath, officecli, browser string) (result, bool, error) {
	issues := []officeProjectIssue{}
	artifacts := []result{}
	for _, definition := range project.Diagrams {
		identity, err := readDiagramIdentity(definition.Spec)
		if err != nil {
			return nil, false, err
		}
		factIDs := make([]string, 0, len(identity.Facts))
		for _, fact := range identity.Facts {
			factIDs = append(factIDs, fact.FactID)
		}
		expectedLabels := diagramExpectedLabels(identity)
		for _, placement := range definition.Placements {
			var target string
			for _, deliverable := range project.Deliverables {
				if deliverable.DeliverableID == placement.DeliverableID {
					target = resolveProjectPath(projectDir, deliverable.Path)
					break
				}
			}
			renderer := placement.Renderer
			if renderer == "" {
				renderer = "shapes"
			}
			verified, err := documentContainsDiagramEvidence(target, identity.DiagramID, factIDs, renderer == "shapes", len(identity.Edges))
			if err != nil || !verified {
				message := "native DiagramSpec identity or fact bindings were not found in the editable document"
				if err != nil {
					message = err.Error()
				}
				issues = append(issues, officeProjectIssue{Code: "diagram.native_readback_failed", DeliverableID: placement.DeliverableID, Message: message})
				continue
			}
			visibleText, err := extractOfficePackageVisibleText(target)
			if err != nil {
				issues = append(issues, officeProjectIssue{Code: "diagram.native_text_readback_failed", DeliverableID: placement.DeliverableID, Message: err.Error()})
				continue
			}
			if missing := missingDiagramLabels(visibleText, expectedLabels); len(missing) > 0 {
				issues = append(issues, officeProjectIssue{Code: "diagram.native_semantics_mismatch", DeliverableID: placement.DeliverableID, Message: "visible diagram labels are missing: " + strings.Join(missing, ", ")})
			}
		}
		if definition.Export != nil {
			svgPath := resolveProjectPath(projectDir, definition.Export.SVGPath)
			body, err := os.ReadFile(svgPath)
			if err != nil || !bytes.Contains(body, []byte(`data-diagram-id="`+identity.DiagramID+`"`)) || bytes.Contains(bytes.ToLower(body), []byte("<script")) || bytes.Contains(bytes.ToLower(body), []byte("<foreignobject")) {
				message := "SVG identity or safety checks failed"
				if err != nil {
					message = err.Error()
				}
				issues = append(issues, officeProjectIssue{Code: "diagram.svg_readback_failed", Message: message})
			} else if visibleText, textErr := extractSVGText(body); textErr != nil {
				issues = append(issues, officeProjectIssue{Code: "diagram.svg_text_readback_failed", Message: textErr.Error()})
			} else if missing := missingDiagramLabels(visibleText, expectedLabels); len(missing) > 0 {
				issues = append(issues, officeProjectIssue{Code: "diagram.svg_semantics_mismatch", Message: "visible diagram labels are missing: " + strings.Join(missing, ", ")})
			} else {
				artifacts = append(artifacts, result{"diagramId": identity.DiagramID, "format": "svg", "path": svgPath})
			}
			if definition.Export.PDFPath != "" {
				pdfPath := resolveProjectPath(projectDir, definition.Export.PDFPath)
				if _, err := pdfcpuJSON("validate", pdfPath); err != nil {
					issues = append(issues, officeProjectIssue{Code: "diagram.pdf_readback_failed", Message: err.Error()})
				} else if browser == "" {
					issues = append(issues, officeProjectIssue{Code: "diagram.pdf_browser_missing", Message: "a supported Chromium browser is required for diagram PDF semantic readback"})
				} else if visibleText, textErr := extractPDFText(browser, pdfPath); textErr != nil {
					issues = append(issues, officeProjectIssue{Code: "diagram.pdf_text_readback_failed", Message: textErr.Error()})
				} else if missing := missingDiagramLabels(visibleText, expectedLabels); len(missing) > 0 {
					issues = append(issues, officeProjectIssue{Code: "diagram.pdf_semantics_mismatch", Message: "visible diagram labels are missing: " + strings.Join(missing, ", ")})
				} else {
					artifacts = append(artifacts, result{"diagramId": identity.DiagramID, "format": "pdf", "path": pdfPath})
				}
			}
		}
		// Recompute deterministic layout evidence during every independent check.
		// Generated output directories may be copied, downloaded, or packaged
		// without their private .acceptance workspace; requiring that mutable
		// directory made otherwise valid deliveries impossible to re-verify.
		evidence, err := generateDiagramEvidence(definition.Spec, identity.DiagramID, themePath, officecli)
		communicationInvalid := identity.Communication != nil && (!evidence.CommunicationBindingComplete ||
			evidence.CommunicationIntentID != identity.Communication.IntentID ||
			evidence.RepresentationChoiceID != identity.Communication.RepresentationChoiceID)
		if err != nil || evidence.DiagramID != identity.DiagramID ||
			!evidence.FactBindingsComplete || !evidence.StructureComplete || !evidence.ConnectorAttachmentsComplete ||
			!evidence.TypeSelectionPassed || evidence.RequiresSemanticSplit || evidence.EstimatedManualRepairActions != 0 ||
			evidence.GroupCount != 1 || len(evidence.NodeOverlaps) != 0 || len(evidence.TextOverflows) != 0 || evidence.ThemeFingerprint == "" || communicationInvalid {
			message := "deterministic diagram evidence is missing or failed"
			if err != nil {
				message = err.Error()
			}
			issues = append(issues, officeProjectIssue{Code: "diagram.layout_evidence_failed", Message: message})
		}
	}
	return result{"artifacts": artifacts, "issues": issues, "diagramCount": len(project.Diagrams)}, len(issues) == 0, nil
}

func generateDiagramEvidence(spec json.RawMessage, diagramID, themePath, officecli string) (officeProjectDiagramEvidence, error) {
	var evidence officeProjectDiagramEvidence
	workDir, err := os.MkdirTemp("", "office-diagram-check-")
	if err != nil {
		return evidence, err
	}
	defer os.RemoveAll(workDir)
	specPath := filepath.Join(workDir, diagramID+".json")
	svgPath := filepath.Join(workDir, diagramID+".svg")
	evidencePath := filepath.Join(workDir, diagramID+".evidence.json")
	if err := os.WriteFile(specPath, spec, 0o600); err != nil {
		return evidence, err
	}
	call := []string{"diagram", specPath, "--out", svgPath, "--theme", themePath, "--evidence-out", evidencePath, "--json"}
	if output, err := commandCombinedOutput(officecli, call...); err != nil {
		return evidence, fmt.Errorf("recompute DiagramSpec %s evidence: %s", diagramID, strings.TrimSpace(output))
	}
	body, err := os.ReadFile(evidencePath)
	if err != nil {
		return evidence, err
	}
	if err := json.Unmarshal(body, &evidence); err != nil {
		return officeProjectDiagramEvidence{}, err
	}
	return evidence, nil
}

func diagramExpectedLabels(identity officeProjectDiagramIdentity) []string {
	seen := map[string]bool{}
	labels := []string{}
	for _, node := range identity.Nodes {
		label := normalizeSemanticText(node.Label)
		if label != "" && !seen[label] {
			seen[label] = true
			labels = append(labels, label)
		}
	}
	for _, edge := range identity.Edges {
		label := normalizeSemanticText(edge.Label)
		if label != "" && !seen[label] {
			seen[label] = true
			labels = append(labels, label)
		}
	}
	return labels
}

func missingDiagramLabels(visibleText string, expected []string) []string {
	visible := compactDiagramText(visibleText)
	missing := []string{}
	for _, label := range expected {
		if !strings.Contains(visible, compactDiagramText(label)) {
			missing = append(missing, label)
		}
	}
	return missing
}

func compactDiagramText(value string) string {
	return strings.Join(strings.Fields(normalizeSemanticText(value)), "")
}

func extractOfficePackageVisibleText(path string) (string, error) {
	archive, err := zip.OpenReader(path)
	if err != nil {
		return "", err
	}
	defer archive.Close()
	values := []string{}
	for _, entry := range archive.File {
		if !strings.HasSuffix(strings.ToLower(entry.Name), ".xml") {
			continue
		}
		reader, err := entry.Open()
		if err != nil {
			return "", err
		}
		decoder := xml.NewDecoder(io.LimitReader(reader, 32*1024*1024))
		textDepth := 0
		for {
			token, tokenErr := decoder.Token()
			if errors.Is(tokenErr, io.EOF) {
				break
			}
			if tokenErr != nil {
				reader.Close()
				return "", fmt.Errorf("Office package text readback failed for %s: %w", entry.Name, tokenErr)
			}
			switch typed := token.(type) {
			case xml.StartElement:
				if typed.Name.Local == "t" {
					textDepth++
				}
			case xml.EndElement:
				if typed.Name.Local == "t" && textDepth > 0 {
					textDepth--
				}
			case xml.CharData:
				if textDepth > 0 && strings.TrimSpace(string(typed)) != "" {
					values = append(values, string(typed))
				}
			}
		}
		if closeErr := reader.Close(); closeErr != nil {
			return "", closeErr
		}
	}
	return normalizeSemanticText(strings.Join(values, " ")), nil
}

func readOfficeBrandLogoHashes(project officeProject, sourceDir string) ([]string, error) {
	if project.Brand.Profile == "" {
		return nil, nil
	}
	body, err := os.ReadFile(resolveProjectPath(sourceDir, project.Brand.Profile))
	if err != nil {
		return nil, err
	}
	var profile officeBrandProfile
	if err := json.Unmarshal(body, &profile); err != nil || profile.SchemaVersion != 1 {
		return nil, errors.New("Office brand profile is invalid")
	}
	hashes := []string{}
	for _, asset := range profile.Assets {
		if strings.EqualFold(asset.Role, "logo") && sha256Pattern.MatchString(asset.Sha256) {
			hashes = append(hashes, strings.ToLower(asset.Sha256))
		}
	}
	sort.Strings(hashes)
	return slices.Compact(hashes), nil
}

func officePackageThemeGaps(path string, theme officeTheme) ([]string, error) {
	archive, err := zip.OpenReader(path)
	if err != nil {
		return nil, err
	}
	defer archive.Close()
	var body bytes.Buffer
	for _, entry := range archive.File {
		if !strings.HasSuffix(strings.ToLower(entry.Name), ".xml") {
			continue
		}
		reader, err := entry.Open()
		if err != nil {
			return nil, err
		}
		_, copyErr := io.Copy(&body, io.LimitReader(reader, 16*1024*1024))
		closeErr := reader.Close()
		if copyErr != nil {
			return nil, copyErr
		}
		if closeErr != nil {
			return nil, closeErr
		}
	}
	packageText := strings.ToUpper(body.String())
	gaps := []string{}
	for key, value := range theme.Colors {
		token := strings.ToUpper(strings.TrimPrefix(value, "#"))
		if token != "" && !strings.Contains(packageText, token) {
			gaps = append(gaps, "color."+key)
		}
	}
	for key, value := range theme.Fonts {
		if value != "" && !strings.Contains(packageText, strings.ToUpper(value)) {
			gaps = append(gaps, "font."+key)
		}
	}
	sort.Strings(gaps)
	return gaps, nil
}

func officePackageMatchingAssets(path string, expected []string) ([]string, error) {
	if len(expected) == 0 {
		return nil, nil
	}
	expectedSet := map[string]bool{}
	for _, hash := range expected {
		expectedSet[strings.ToLower(hash)] = true
	}
	archive, err := zip.OpenReader(path)
	if err != nil {
		return nil, err
	}
	defer archive.Close()
	found := []string{}
	for _, entry := range archive.File {
		if strings.HasSuffix(strings.ToLower(entry.Name), ".xml") || strings.HasSuffix(entry.Name, "/") {
			continue
		}
		reader, err := entry.Open()
		if err != nil {
			return nil, err
		}
		hasher := sha256.New()
		_, copyErr := io.Copy(hasher, io.LimitReader(reader, 32*1024*1024))
		closeErr := reader.Close()
		if copyErr != nil {
			return nil, copyErr
		}
		if closeErr != nil {
			return nil, closeErr
		}
		digest := hex.EncodeToString(hasher.Sum(nil))
		if expectedSet[digest] {
			found = append(found, digest)
		}
	}
	sort.Strings(found)
	return slices.Compact(found), nil
}

func editableDeliverablesShareLogo(project officeProject, matches map[string][]string) bool {
	var intersection map[string]bool
	for _, item := range project.Deliverables {
		if item.Format == "pdf" {
			continue
		}
		current := map[string]bool{}
		for _, hash := range matches[item.DeliverableID] {
			current[hash] = true
		}
		if intersection == nil {
			intersection = current
			continue
		}
		for hash := range intersection {
			if !current[hash] {
				delete(intersection, hash)
			}
		}
	}
	return len(intersection) > 0
}

func extractSVGText(body []byte) (string, error) {
	decoder := xml.NewDecoder(bytes.NewReader(body))
	values := []string{}
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", fmt.Errorf("SVG text readback failed: %w", err)
		}
		if text, ok := token.(xml.CharData); ok && strings.TrimSpace(string(text)) != "" {
			values = append(values, string(text))
		}
	}
	return normalizeSemanticText(strings.Join(values, " ")), nil
}

func openOfficeProjectExecutionCheckpoint(project officeProject, projectPath, outDir string, restart bool) (string, string, *officeProjectExecutionCheckpoint, error) {
	projectHash, err := fileSHA256(projectPath)
	if err != nil {
		return "", "", nil, err
	}
	name := "." + filepath.Base(outDir) + ".office-project-work-" + projectHash[:12]
	stage := filepath.Join(filepath.Dir(outDir), name)
	checkpointPath := filepath.Join(stage, "checkpoint.json")
	if restart {
		if err := os.RemoveAll(stage); err != nil {
			return "", "", nil, fmt.Errorf("restart OfficeProject checkpoint: %w", err)
		}
	}
	checkpoint := &officeProjectExecutionCheckpoint{
		SchemaVersion: 1, ProjectID: project.ProjectID, ProjectSHA256: projectHash,
		OutputDir: outDir, Completed: map[string]officeProjectCheckpointOutput{},
		Stages: map[string]officeProjectStageCheckpoint{}, ApprovedReviews: map[string]bool{},
	}
	if body, readErr := os.ReadFile(checkpointPath); readErr == nil {
		var existing officeProjectExecutionCheckpoint
		if json.Unmarshal(body, &existing) != nil || existing.SchemaVersion != 1 || existing.ProjectID != project.ProjectID || existing.ProjectSHA256 != projectHash || !strings.EqualFold(existing.OutputDir, outDir) || existing.Completed == nil {
			return "", "", nil, errors.New("OfficeProject checkpoint is invalid or belongs to another execution; rerun with --restart=true")
		}
		if existing.Stages == nil {
			existing.Stages = map[string]officeProjectStageCheckpoint{}
		}
		if existing.ApprovedReviews == nil {
			existing.ApprovedReviews = map[string]bool{}
		}
		checkpoint = &existing
	} else if !errors.Is(readErr, os.ErrNotExist) {
		return "", "", nil, readErr
	} else if info, statErr := os.Stat(stage); statErr == nil && info.IsDir() {
		return "", "", nil, errors.New("OfficeProject work directory exists without a valid checkpoint; rerun with --restart=true")
	}
	if err := os.MkdirAll(stage, 0o755); err != nil {
		return "", "", nil, err
	}
	if err := saveOfficeProjectExecutionCheckpoint(checkpointPath, checkpoint); err != nil {
		return "", "", nil, err
	}
	return stage, checkpointPath, checkpoint, nil
}

func saveOfficeProjectExecutionCheckpoint(path string, checkpoint *officeProjectExecutionCheckpoint) error {
	body, err := json.MarshalIndent(checkpoint, "", "  ")
	if err != nil {
		return err
	}
	body = append(body, '\n')
	return os.WriteFile(path, body, 0o600)
}

func restoreOfficeProjectCheckpointOutputs(checkpoint *officeProjectExecutionCheckpoint, stage string, deliverables map[string]officeProjectDeliverable) (map[string]string, error) {
	staged := map[string]string{}
	for id, receipt := range checkpoint.Completed {
		item, ok := deliverables[id]
		if !ok || filepath.Base(item.Path) != filepath.Base(receipt.Path) || !sha256Pattern.MatchString(receipt.SHA256) {
			return nil, fmt.Errorf("OfficeProject checkpoint contains an invalid deliverable receipt: %s", id)
		}
		path := filepath.Join(stage, filepath.Base(receipt.Path))
		actual, err := fileSHA256(path)
		if err != nil || actual != receipt.SHA256 {
			return nil, fmt.Errorf("OfficeProject checkpoint artifact failed integrity verification: %s; rerun with --restart=true", id)
		}
		staged[id] = path
	}
	return staged, nil
}

func restoredOfficeProjectDeliverableIDs(staged map[string]string) []string {
	ids := make([]string, 0, len(staged))
	for id := range staged {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func projectAllowsDeterministicRepair(project officeProject, name string) bool {
	if project.ContentVisualPlan == nil {
		return false
	}
	return slices.Contains(project.ContentVisualPlan.RefinementPolicy.DeterministicRepairs, name)
}

func collectOfficePaths(value any, paths *[]string) {
	switch typed := value.(type) {
	case map[string]any:
		if path, ok := typed["path"].(string); ok {
			*paths = append(*paths, path)
		}
		for _, child := range typed {
			collectOfficePaths(child, paths)
		}
	case []any:
		for _, child := range typed {
			collectOfficePaths(child, paths)
		}
	}
}

func excelColumnNumber(letters string) int {
	value := 0
	for _, letter := range strings.ToUpper(letters) {
		if letter < 'A' || letter > 'Z' {
			return 0
		}
		value = value*26 + int(letter-'A'+1)
	}
	return value
}

func excelColumnLetters(number int) string {
	value := ""
	for number > 0 {
		number--
		value = string(rune('A'+number%26)) + value
		number /= 26
	}
	return value
}

func officeSheetUsedRange(officecli, workbook, sheetPath string) (string, int, error) {
	output, err := commandCombinedOutput(officecli, "get", workbook, sheetPath, "--depth", "16", "--json")
	if err != nil {
		return "", 0, fmt.Errorf("read worksheet for print repair: %s", strings.TrimSpace(output))
	}
	var document any
	if err := json.Unmarshal([]byte(output), &document); err != nil {
		return "", 0, err
	}
	paths := []string{}
	collectOfficePaths(document, &paths)
	cellPattern := regexp.MustCompile(`/([A-Za-z]+)([1-9][0-9]*)$`)
	maxColumn, maxRow := 0, 0
	for _, path := range paths {
		if !strings.HasPrefix(path, sheetPath+"/") {
			continue
		}
		match := cellPattern.FindStringSubmatch(path)
		if match == nil {
			continue
		}
		column := excelColumnNumber(match[1])
		row, _ := strconv.Atoi(match[2])
		maxColumn = max(maxColumn, column)
		maxRow = max(maxRow, row)
	}
	if maxColumn == 0 || maxRow == 0 {
		return "", 0, fmt.Errorf("worksheet %s has no readable used range", sheetPath)
	}
	return "A1:" + excelColumnLetters(maxColumn) + strconv.Itoa(maxRow), maxColumn, nil
}

func applyOfficeProjectDeterministicRepairs(project officeProject, inspection result, staged map[string]string, projectDir, officecli, browser string, checkpoint *officeProjectExecutionCheckpoint, checkpointPath string) ([]result, error) {
	fitTables := projectAllowsDeterministicRepair(project, "fit_table")
	reflowText := projectAllowsDeterministicRepair(project, "reflow_text")
	relayoutVisual := projectAllowsDeterministicRepair(project, "relayout_visual")
	if !fitTables && !reflowText && !relayoutVisual {
		return nil, nil
	}
	actions := []result{}
	repaired := map[string]bool{}
	repairedDeliverables := map[string]bool{}
	if fitTables {
		receipts, _ := inspection["officeIssues"].(map[string]result)
		for deliverableID, receipt := range receipts {
			blocking, ok := receipt["blockingIssues"].([]officeCLIIssue)
			if !ok {
				continue
			}
			for _, issue := range blocking {
				if issue.Subtype != "excel_print_layout" || repaired[deliverableID+"\x00"+issue.Path] {
					continue
				}
				workbook := staged[deliverableID]
				if !strings.EqualFold(filepath.Ext(workbook), ".xlsx") {
					continue
				}
				usedRange, columns, err := officeSheetUsedRange(officecli, workbook, issue.Path)
				if err != nil {
					return nil, err
				}
				orientation := "portrait"
				if columns >= 8 {
					orientation = "landscape"
				}
				output, err := commandCombinedOutput(officecli, "set", workbook, issue.Path,
					"--prop", "printarea="+usedRange, "--prop", "fittopage=1x0", "--prop", "orientation="+orientation, "--json")
				if err != nil {
					return nil, fmt.Errorf("repair worksheet print contract: %s", strings.TrimSpace(output))
				}
				if output, err := commandCombinedOutput(officecli, "close", workbook, "--json"); err != nil {
					return nil, fmt.Errorf("flush repaired worksheet: %s", strings.TrimSpace(output))
				}
				repaired[deliverableID+"\x00"+issue.Path] = true
				repairedDeliverables[deliverableID] = true
				actions = append(actions, result{"repair": "fit_table", "deliverableId": deliverableID, "path": issue.Path, "printArea": usedRange, "fitToPage": "1x0", "orientation": orientation})
			}
		}
	}

	issueCodes := map[string]bool{}
	if issues, ok := inspection["issues"].([]officeProjectIssue); ok {
		for _, issue := range issues {
			issueCodes[issue.Code+"\x00"+issue.DeliverableID] = true
		}
	}
	visualReuse, _ := inspection["visualAssetReuse"].(result)
	readback, _ := visualReuse["layoutReadback"].(result)
	placements, _ := readback["placements"].([]result)
	visualAssets := map[string]officeVisualAsset{}
	for _, asset := range project.VisualAssets {
		visualAssets[asset.AssetID] = asset
	}
	visualLayouts := map[string]officeDeliverableLayout{}
	if project.ContentVisualPlan != nil {
		for _, layout := range project.ContentVisualPlan.Layouts {
			visualLayouts[layout.DeliverableID] = layout
		}
	}
	for _, placement := range placements {
		deliverableID, _ := placement["deliverableId"].(string)
		assetID, _ := placement["assetId"].(string)
		placementID, _ := placement["placementId"].(string)
		path, _ := placement["path"].(string)
		bounds, boundsOK := placement["bounds"].(officeNormalizedRect)
		render, _ := placement["render"].(result)
		readable, readabilityKnown := render["readable"].(bool)
		if deliverableID == "" || path == "" || !boundsOK {
			continue
		}
		document := staged[deliverableID]
		asset := visualAssets[assetID]
		pixelWidth, pixelHeight := 0, 0
		if asset.NormalizedPixelWidth != nil && asset.NormalizedPixelHeight != nil {
			pixelWidth, pixelHeight = *asset.NormalizedPixelWidth, *asset.NormalizedPixelHeight
		} else if asset.PixelWidth != nil && asset.PixelHeight != nil {
			pixelWidth, pixelHeight = *asset.PixelWidth, *asset.PixelHeight
		}
		aspect := visualAssetAspect(asset, pixelWidth, pixelHeight)
		switch strings.ToLower(filepath.Ext(document)) {
		case ".pptx":
			needsRelayout := readabilityKnown && !readable && issueCodes["quality.visual_render_unreadable\x00"+deliverableID]
			needsRelayout = needsRelayout || issueCodes["quality.visual_aspect_distortion\x00"+deliverableID]
			needsRelayout = needsRelayout || issueCodes["quality.visual_text_overlap\x00"+deliverableID]
			if !relayoutVisual || !needsRelayout {
				continue
			}
			root, err := officeCLIGetNode(officecli, document, "/", 0)
			if err != nil {
				return nil, err
			}
			slideWidth, okWidth := officeLengthPoints(root.Format["slideWidth"])
			slideHeight, okHeight := officeLengthPoints(root.Format["slideHeight"])
			if !okWidth || !okHeight || slideWidth <= 0 || slideHeight <= 0 {
				return nil, errors.New("cannot deterministically relayout a visual without slide dimensions")
			}
			slidePath := path
			if index := strings.Index(slidePath, "/picture["); index >= 0 {
				slidePath = slidePath[:index]
			}
			slide, err := officeCLIGetNode(officecli, document, slidePath, 1)
			if err != nil {
				return nil, err
			}
			occupied := []officeRect{}
			for _, child := range slide.Children {
				if child.Path == path {
					continue
				}
				x, okX := officeLengthPoints(child.Format["x"])
				y, okY := officeLengthPoints(child.Format["y"])
				width, okW := officeLengthPoints(child.Format["width"])
				height, okH := officeLengthPoints(child.Format["height"])
				if okX && okY && okW && okH && width > 0 && height > 0 {
					occupied = append(occupied, officeRect{X: x, Y: y, Width: width, Height: height})
				}
			}
			layout := visualLayouts[deliverableID]
			candidate, err := solveSlideVisualBounds(slideWidth, slideHeight, aspect, asset.Role, layout.Density, layout.LayoutIntent.ReadingFlow, occupied)
			if err != nil {
				continue
			}
			background := officeVisualBackgroundKind(slide)
			candidates := visualRelayoutCandidatesForAsset(projectDir, asset, background, candidate, aspect, slideWidth, slideHeight)
			selectedName := ""
			selected := officeNormalizedRect{}
			currentCandidate := -1
			for index, option := range candidates {
				if math.Abs(option.Bounds.X-bounds.X) < 0.001 && math.Abs(option.Bounds.Y-bounds.Y) < 0.001 &&
					math.Abs(option.Bounds.Width-bounds.Width) < 0.001 && math.Abs(option.Bounds.Height-bounds.Height) < 0.001 {
					currentCandidate = index
					break
				}
			}
			nextCandidate := currentCandidate + 1
			if nextCandidate >= 0 && nextCandidate < len(candidates) {
				selectedName, selected = candidates[nextCandidate].Name, candidates[nextCandidate].Bounds
			}
			if selectedName == "" {
				continue
			}
			selectedOption := candidates[nextCandidate]
			properties := []string{
				"--prop", fmt.Sprintf("x=%.3fpt", selected.X*slideWidth),
				"--prop", fmt.Sprintf("y=%.3fpt", selected.Y*slideHeight),
				"--prop", fmt.Sprintf("width=%.3fpt", selected.Width*slideWidth),
				"--prop", fmt.Sprintf("height=%.3fpt", selected.Height*slideHeight),
			}
			if selectedOption.AssetPath != "" {
				properties = append(properties, "--prop", "src="+selectedOption.AssetPath)
				properties = append(properties, "--prop", "alt="+visualMarker(assetID, placementID, selectedOption.VariantID))
			}
			properties = append(properties, "--json")
			output, err := commandCombinedOutput(officecli, append([]string{"set", document, path}, properties...)...)
			if err != nil {
				return nil, fmt.Errorf("relayout unreadable PowerPoint visual: %s", strings.TrimSpace(output))
			}
			repairedDeliverables[deliverableID] = true
			actions = append(actions, result{"repair": "relayout_visual", "deliverableId": deliverableID, "path": path, "candidate": selectedName, "bounds": selected, "variantId": selectedOption.VariantID, "candidateCount": len(candidates), "comparison": "each candidate uses an actual media/layout variant, then is independently rendered before acceptance"})
		case ".docx":
			if !reflowText {
				continue
			}
			sparsePDF := false
			for _, item := range project.Deliverables {
				if item.Format == "pdf" && item.DerivedFrom == deliverableID && issueCodes["quality.document_sparse_layout\x00"+item.DeliverableID] {
					sparsePDF = true
					break
				}
			}
			needsReflow := sparsePDF || issueCodes["quality.visual_aspect_distortion\x00"+deliverableID]
			needsReflow = needsReflow || issueCodes["quality.visual_render_unreadable\x00"+deliverableID]
			if !needsReflow {
				continue
			}
			width := min(5.5, max(4.8, bounds.Width*8.27))
			height := width / aspect
			if math.Abs(bounds.Width*8.27-width) < 0.02 && math.Abs(bounds.Height*11.69-height) < 0.02 {
				continue
			}
			output, err := commandCombinedOutput(officecli, "set", document, path,
				"--prop", fmt.Sprintf("width=%.3fin", width),
				"--prop", fmt.Sprintf("height=%.3fin", height), "--json")
			if err != nil {
				return nil, fmt.Errorf("reflow Word visual to remove spill page: %s", strings.TrimSpace(output))
			}
			repairedDeliverables[deliverableID] = true
			actions = append(actions, result{"repair": "reflow_text", "deliverableId": deliverableID, "path": path, "widthInches": width, "heightInches": height})
		}
	}
	if len(actions) == 0 {
		return nil, nil
	}
	for deliverableID := range repairedDeliverables {
		if output, err := commandCombinedOutput(officecli, "close", staged[deliverableID], "--json"); err != nil {
			return nil, fmt.Errorf("flush deterministically repaired %s: %s", deliverableID, strings.TrimSpace(output))
		}
	}
	for id, path := range staged {
		if strings.EqualFold(filepath.Ext(path), ".pdf") {
			continue
		}
		hash, err := fileSHA256(path)
		if err != nil {
			return nil, err
		}
		checkpoint.Completed[id] = officeProjectCheckpointOutput{Path: filepath.Base(path), SHA256: hash}
	}
	for _, item := range project.Deliverables {
		if item.Format != "pdf" || !repairedDeliverables[item.DerivedFrom] {
			continue
		}
		source := staged[item.DerivedFrom]
		target := staged[item.DeliverableID]
		call := []string{"export", source, "--out", target, "--officecli", officecli, "--browser", browser, "--force"}
		if output, err := commandCombinedOutput(os.Args[0], call...); err != nil {
			return nil, fmt.Errorf("re-export %s after deterministic repair: %s", item.DeliverableID, strings.TrimSpace(output))
		}
		hash, err := fileSHA256(target)
		if err != nil {
			return nil, err
		}
		checkpoint.Completed[item.DeliverableID] = officeProjectCheckpointOutput{Path: filepath.Base(target), SHA256: hash}
	}
	if err := saveOfficeProjectExecutionCheckpoint(checkpointPath, checkpoint); err != nil {
		return nil, err
	}
	return actions, nil
}

func projectExecuteCommand(args []string) (returnErr error) {
	opts, positional, err := parseOptions(args)
	if err != nil {
		return err
	}
	if len(positional) != 1 || opts["out-dir"] == "" {
		return errors.New(commandUsage("project-execute"))
	}
	project, projectPath, err := readOfficeProject(positional[0])
	if err != nil {
		return err
	}
	emitter := newAgentEventEmitter(opts, project.ProjectID, "project-execute")
	emitter.taskStarted("已接收 OfficeProject，开始校验材料、阶段产物和执行配置", "material_parse")
	activeStageID := "project_preflight"
	activeStageName := "执行前校验"
	defer func() {
		if returnErr == nil {
			return
		}
		if _, paused := returnErr.(*officeProjectReviewRequiredError); paused {
			return
		}
		emitter.taskFailed(returnErr.Error(), activeStageID, activeStageName)
	}()
	if project.Goal.ProjectPhase == "intake" {
		return errors.New("OfficeProject intake phase must be planned and bound to executable templates or baseline edits before execution")
	}
	if err := validateRuntimeAgentProductionForExecution(project); err != nil {
		return err
	}
	var previousProject *officeProject
	var impact *officeProjectImpact
	existingDir := ""
	if opts["previous-project"] != "" || opts["existing-dir"] != "" {
		if opts["previous-project"] == "" || opts["existing-dir"] == "" {
			return errors.New("incremental execution requires both --previous-project and --existing-dir")
		}
		previous, _, err := readOfficeProject(opts["previous-project"])
		if err != nil {
			return err
		}
		calculated, err := calculateProjectImpact(previous, project)
		if err != nil {
			return err
		}
		absoluteExistingDir, err := filepath.Abs(opts["existing-dir"])
		if err != nil {
			return err
		}
		info, err := os.Stat(absoluteExistingDir)
		if err != nil || !info.IsDir() {
			return errors.New("incremental execution existing directory was not found")
		}
		previousProject = &previous
		impact = &calculated
		existingDir = absoluteExistingDir
	}
	officecli := findOfficeCLI(opts["officecli"])
	if officecli == "" {
		return errors.New("Office document runtime was not found; install or pass --officecli")
	}
	browser := findBrowser(opts["browser"])
	if (containsFormat(project.Deliverables, "pdf") || projectHasDiagramPDF(project)) && browser == "" {
		return errors.New("a supported Chromium browser is required for PDF delivery")
	}
	outDir, err := filepath.Abs(opts["out-dir"])
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(outDir), 0o755); err != nil {
		return err
	}
	stage, checkpointPath, checkpoint, err := openOfficeProjectExecutionCheckpoint(project, projectPath, outDir, opts["restart"] == "true")
	if err != nil {
		return err
	}
	reviewMode := strings.TrimSpace(opts["review-mode"])
	if reviewMode == "" && project.AgentProduction != nil {
		reviewMode = project.AgentProduction.ReviewMode
	}
	if reviewMode == "" {
		reviewMode = "auto"
	}
	if reviewMode != "auto" && reviewMode != "review" && reviewMode != "high-risk-review" {
		return errors.New("--review-mode must be auto, review or high-risk-review")
	}
	applyApprovedReviewOptions(checkpoint, opts["approve-checkpoint"])
	review := pendingAgentProductionReview(project, reviewMode, checkpoint)
	stopStageID := ""
	if review != nil {
		stopStageID = review.StageID
	}
	if err := registerAgentProductionCheckpoints(project, checkpoint, checkpoint.ProjectSHA256, reviewMode, stopStageID); err != nil {
		return err
	}
	if err := saveOfficeProjectExecutionCheckpoint(checkpointPath, checkpoint); err != nil {
		return err
	}
	if len(checkpoint.Completed) > 0 || len(checkpoint.ApprovedReviews) > 0 {
		emitter.taskResumed("已校验并恢复有效 checkpoint，仅继续未完成阶段", filepath.Base(checkpointPath), "project_preflight")
	}
	emitAgentProductionArtifacts(emitter, project.AgentProduction, checkpoint, stopStageID)
	if review != nil {
		emitter.checkpointSaved(review.StageID, review.StageName, review.CheckpointID, "阶段产物和审阅状态已保存，可确认后继续")
		emitter.reviewRequired(review.StageID, review.StageName, review.CheckpointID, review.Summary, review.RiskCodes)
		return review
	}
	preflightStage := emitter.startStage("project_preflight", "执行前校验", "OfficeProject 与本地材料", "正在校验来源、品牌、资产和执行依赖", "office_production", len(project.Sources)+2)
	defer preflightStage.close()
	projectDir := filepath.Dir(projectPath)
	enterpriseMemoryReceipt, err := verifyEnterpriseMemory(project, projectDir)
	if err != nil {
		return err
	}
	visualAssetsReceipt, err := verifyProjectVisualAssets(project, projectDir)
	if err != nil {
		preflightStage.fail(err.Error())
		return err
	}
	preflightStage.progress(2, "品牌与视觉资产", "品牌、企业记忆和视觉资产绑定已校验")
	verifiedSources := 0
	for _, source := range project.Sources {
		if strings.TrimSpace(source.Path) == "" {
			continue
		}
		actual, err := fileSHA256(resolveProjectPath(projectDir, source.Path))
		if err != nil || actual != source.SHA256 {
			preflightStage.fail("来源材料哈希校验失败")
			return fmt.Errorf("source %s failed integrity verification", source.SourceID)
		}
		verifiedSources++
		preflightStage.progress(verifiedSources+2, source.Title, fmt.Sprintf("已校验 %d/%d 个来源材料", verifiedSources, len(project.Sources)))
	}
	themePath := resolveProjectPath(projectDir, project.Brand.Definition)
	theme, err := readOfficeTheme(themePath)
	if err != nil {
		return err
	}
	if theme.ThemeID != project.Brand.ThemeID || theme.Version != project.Brand.Version {
		preflightStage.fail("品牌主题绑定不一致")
		return errors.New("OfficeProject brand binding does not match the theme definition")
	}
	preparedDiagrams, err := prepareProjectDiagrams(project, stage, themePath, officecli, browser)
	if err != nil {
		return err
	}
	for _, diagram := range preparedDiagrams {
		target := filepath.Join(stage, ".acceptance", "diagrams", diagram.Identity.DiagramID+".json")
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := copyFile(diagram.EvidencePath, target); err != nil {
			return err
		}
	}
	if project.Brand.Profile != "" {
		actualProfileHash, err := fileSHA256(resolveProjectPath(projectDir, project.Brand.Profile))
		if err != nil || actualProfileHash != project.Brand.ProfileSHA256 {
			preflightStage.fail("品牌档案哈希校验失败")
			return errors.New("OfficeProject brand profile failed integrity verification")
		}
	}
	preflightStage.complete("来源材料、品牌、视觉资产和执行依赖均通过校验", "cp-project-preflight")
	emitter.checkpointSaved("project_preflight", "执行前校验", "cp-project-preflight", "执行前校验结果已保存")
	templates := map[string]officeProjectTemplate{}
	for _, item := range project.Templates {
		templates[item.TemplateID] = item
	}
	records := map[string]map[string]any{}
	for _, item := range project.Records {
		records[item.RecordID] = item.Data
	}
	byID := map[string]officeProjectDeliverable{}
	for _, item := range project.Deliverables {
		byID[item.DeliverableID] = item
	}
	sources := map[string]officeProjectSource{}
	for _, item := range project.Sources {
		sources[item.SourceID] = item
	}
	staged, err := restoreOfficeProjectCheckpointOutputs(checkpoint, stage, byID)
	if err != nil {
		return err
	}
	resumedDeliverables := restoredOfficeProjectDeliverableIDs(staged)
	editableTotal := 0
	pdfTotal := 0
	for _, item := range project.Deliverables {
		if item.Format == "pdf" {
			pdfTotal++
		} else {
			editableTotal++
		}
	}
	activeStageID = "office_production"
	activeStageName = "Word、Excel、PPT 差异化制作"
	officeStage := emitter.startStage(activeStageID, activeStageName, "Office 可编辑文件", "正在生成、更新或恢复可编辑 Office 文件", "pdf_derivation", editableTotal)
	defer officeStage.close()
	var pdfStage *agentStage
	editableCompleted := 0
	pdfCompleted := 0
	visualPlacements := []officeVisualPlacement{}
	// OfficeCLI can keep a resident process-local session after readback commands.
	// Close every staged editable document before the stage cleanup defer runs so
	// Windows cannot retain an otherwise successful transaction directory.
	defer func() {
		for _, path := range staged {
			if !strings.EqualFold(filepath.Ext(path), ".pdf") {
				_, _ = commandCombinedOutput(officecli, "close", path, "--json")
			}
		}
	}()
	for _, id := range project.ExecutionOrder {
		item := byID[id]
		target := filepath.Join(stage, filepath.Base(item.Path))
		if staged[id] != "" {
			if item.Format == "pdf" {
				if pdfStage == nil {
					officeStage.complete(fmt.Sprintf("已完成 %d 个可编辑文件", editableCompleted), "cp-office-production")
					activeStageID, activeStageName = "pdf_derivation", "PDF 派生"
					pdfStage = emitter.startStage(activeStageID, activeStageName, item.Path, "正在恢复或生成 PDF 派生文件", "delivery_validation", pdfTotal)
					defer pdfStage.close()
				}
				pdfCompleted++
				pdfStage.progress(pdfCompleted, item.Path, fmt.Sprintf("已从 checkpoint 恢复 %d/%d 个 PDF", pdfCompleted, pdfTotal))
			} else {
				editableCompleted++
				officeStage.progress(editableCompleted, item.Path, fmt.Sprintf("已从 checkpoint 恢复 %d/%d 个可编辑文件", editableCompleted, editableTotal))
			}
			continue
		}
		if impact != nil && !impact.AffectedSet[id] {
			previousItem := officeProjectDeliverable{}
			for _, candidate := range previousProject.Deliverables {
				if candidate.DeliverableID == id {
					previousItem = candidate
					break
				}
			}
			if previousItem.DeliverableID == "" {
				return fmt.Errorf("incremental execution cannot reuse unknown prior deliverable: %s", id)
			}
			if err := copyFile(filepath.Join(existingDir, filepath.Base(previousItem.Path)), target); err != nil {
				return fmt.Errorf("reuse unchanged %s: %w", id, err)
			}
			staged[id] = target
			hash, hashErr := fileSHA256(target)
			if hashErr != nil {
				return hashErr
			}
			checkpoint.Completed[id] = officeProjectCheckpointOutput{Path: filepath.Base(target), SHA256: hash}
			if err := saveOfficeProjectExecutionCheckpoint(checkpointPath, checkpoint); err != nil {
				return err
			}
			continue
		}
		if item.Format == "pdf" {
			if pdfStage == nil {
				officeStage.complete(fmt.Sprintf("已生成或恢复 %d/%d 个可编辑文件", editableCompleted, editableTotal), "cp-office-production")
				emitter.checkpointSaved("office_production", "Word、Excel、PPT 差异化制作", "cp-office-production", "可编辑文件阶段已保存")
				activeStageID, activeStageName = "pdf_derivation", "PDF 派生"
				pdfStage = emitter.startStage(activeStageID, activeStageName, item.Path, "正在从已验收的可编辑源文件派生 PDF", "delivery_validation", pdfTotal)
				defer pdfStage.close()
			}
			source := staged[item.DerivedFrom]
			if source == "" {
				return fmt.Errorf("PDF source was not generated before %s", item.DeliverableID)
			}
			renderSource, err := prepareProjectPDFSource(item.DerivedFrom, item.DeliverableID, source, stage, officecli, preparedDiagrams)
			if err != nil {
				return err
			}
			call := []string{"export", renderSource, "--out", target, "--officecli", officecli, "--browser", browser}
			if output, err := commandCombinedOutput(os.Args[0], call...); err != nil {
				return fmt.Errorf("export %s: %s", item.DeliverableID, strings.TrimSpace(output))
			}
			if renderSource != source {
				if output, err := commandCombinedOutput(officecli, "close", renderSource, "--json"); err != nil {
					return fmt.Errorf("release %s PDF render source: %s", item.DeliverableID, strings.TrimSpace(output))
				}
				// Windows may release a resident OfficeCLI document handle a few
				// milliseconds after the close receipt. Give the filesystem one
				// bounded scheduling turn before checkpoint cleanup.
				time.Sleep(250 * time.Millisecond)
			}
		} else if item.BaselineSourceID != "" {
			baseline := sources[item.BaselineSourceID]
			baselinePath := resolveProjectPath(projectDir, baseline.Path)
			// An affected living-document revision starts from the user's previous
			// accepted output. Applying the current deterministic edit script on top
			// preserves manual wording and layout changes instead of silently
			// regenerating from the original historical baseline.
			if impact != nil {
				for _, previousItem := range previousProject.Deliverables {
					if previousItem.DeliverableID == item.DeliverableID {
						baselinePath = filepath.Join(existingDir, filepath.Base(previousItem.Path))
						break
					}
				}
			}
			if strings.TrimPrefix(strings.ToLower(filepath.Ext(baselinePath)), ".") != item.Format {
				return fmt.Errorf("baseline format does not match %s", item.DeliverableID)
			}
			if err := copyFile(baselinePath, target); err != nil {
				return fmt.Errorf("copy baseline for %s: %w", item.DeliverableID, err)
			}
			editScript := resolveProjectPath(projectDir, item.EditScript)
			if item.EditScriptSHA256 != "" {
				actualEditHash, hashErr := fileSHA256(editScript)
				if hashErr != nil || actualEditHash != item.EditScriptSHA256 {
					return fmt.Errorf("edit script for %s failed integrity verification", item.DeliverableID)
				}
			}
			if output, err := commandCombinedOutput(officecli, "batch", target, "--input", editScript, "--json"); err != nil {
				return fmt.Errorf("edit existing %s: %s", item.DeliverableID, strings.TrimSpace(output))
			}
			if err := applyThemeToDocument(target, themePath, officecli); err != nil {
				return fmt.Errorf("apply theme to %s: %w", item.DeliverableID, err)
			}
		} else {
			template := templates[item.TemplateID]
			if template.TemplateID == "" {
				return fmt.Errorf("editable deliverable %s has no template", item.DeliverableID)
			}
			templatePath := resolveProjectPath(projectDir, template.Path)
			actualHash, err := fileSHA256(templatePath)
			if err != nil || actualHash != template.SHA256 {
				return fmt.Errorf("template %s failed integrity verification", template.TemplateID)
			}
			data := projectMergeData(project, records[item.RecordID])
			dataPath := filepath.Join(stage, "."+item.DeliverableID+".data.json")
			body, _ := json.Marshal(data)
			if err := os.WriteFile(dataPath, body, 0o600); err != nil {
				return err
			}
			if output, err := commandCombinedOutput(officecli, "merge", templatePath, target, "--data", dataPath, "--json"); err != nil {
				return fmt.Errorf("merge %s: %s", item.DeliverableID, strings.TrimSpace(output))
			}
			if err := applyThemeToDocument(target, themePath, officecli); err != nil {
				return fmt.Errorf("apply theme to %s: %w", item.DeliverableID, err)
			}
		}
		if item.Format != "pdf" {
			if err := applyProjectDiagrams(item.DeliverableID, target, themePath, officecli, preparedDiagrams); err != nil {
				return err
			}
			placements, err := applyProjectAdaptiveComposition(project, item.DeliverableID, target, projectDir, officecli)
			if err != nil {
				return err
			}
			visualPlacements = append(visualPlacements, placements...)
			if output, err := commandCombinedOutput(officecli, "close", target, "--json"); err != nil {
				return fmt.Errorf("flush %s: %s", item.DeliverableID, strings.TrimSpace(output))
			}
		}
		staged[id] = target
		hash, hashErr := fileSHA256(target)
		if hashErr != nil {
			return hashErr
		}
		checkpoint.Completed[id] = officeProjectCheckpointOutput{Path: filepath.Base(target), SHA256: hash}
		if err := saveOfficeProjectExecutionCheckpoint(checkpointPath, checkpoint); err != nil {
			return err
		}
		checkpointID := "cp-deliverable-" + id
		if item.Format == "pdf" {
			pdfCompleted++
			pdfStage.progress(pdfCompleted, item.Path, fmt.Sprintf("已完成 %d/%d 个 PDF", pdfCompleted, pdfTotal))
			emitter.artifactReady("pdf_derivation", "PDF 派生", item.Path, "PDF 已生成并写入隔离工作目录", checkpointID, "delivery_validation")
		} else {
			editableCompleted++
			officeStage.progress(editableCompleted, item.Path, fmt.Sprintf("已完成 %d/%d 个可编辑文件", editableCompleted, editableTotal))
			emitter.artifactReady("office_production", "Word、Excel、PPT 差异化制作", item.Path, "可编辑源文件已生成并写入隔离工作目录", checkpointID, "pdf_derivation")
		}
		emitter.checkpointSaved(activeStageID, activeStageName, checkpointID, "产物哈希和执行状态已保存")
	}
	if pdfStage == nil {
		officeStage.complete(fmt.Sprintf("已生成或恢复 %d/%d 个可编辑文件", editableCompleted, editableTotal), "cp-office-production")
	} else {
		pdfStage.complete(fmt.Sprintf("已生成或恢复 %d/%d 个 PDF", pdfCompleted, pdfTotal), "cp-pdf-derivation")
		emitter.checkpointSaved("pdf_derivation", "PDF 派生", "cp-pdf-derivation", "PDF 派生阶段已保存")
	}
	if err := writeVisualPlacementReceipt(filepath.Join(stage, ".acceptance", "visual", "placements.json"), visualPlacements); err != nil {
		return err
	}
	checkProject := project
	for index := range checkProject.Deliverables {
		checkProject.Deliverables[index].Path = staged[checkProject.Deliverables[index].DeliverableID]
	}
	activeStageID, activeStageName = "delivery_validation", "真实渲染与质量验收"
	emitter.emit(agentProgressEvent{Event: "task.validating", Status: "running", StageID: activeStageID, StageName: activeStageName, Summary: "正在回读 Office 结构、逐页渲染 PDF 并执行整包一致性验收", NextStage: "final_delivery"})
	validationStage := emitter.startStage(activeStageID, activeStageName, "整包验收结果", "正在执行结构、视觉、事实、表达和可编辑性验收", "final_delivery", len(project.Deliverables))
	defer validationStage.close()
	inspection, passed, err := inspectOfficeProject(checkProject, projectDir, projectDir, officecli, browser, filepath.Join(stage, ".renders"))
	if err != nil {
		validationStage.fail(err.Error())
		return err
	}
	refinementAttempts := []result{}
	maxPasses := 1
	if project.ContentVisualPlan != nil {
		maxPasses = project.ContentVisualPlan.RefinementPolicy.MaxPasses
	}
	// MaxPasses counts deterministic repair attempts after the initial
	// inspection. The previous strict-less-than loop ran only two candidates
	// when the policy requested three and ran none when it requested one.
	for attempt := 1; !passed && attempt <= maxPasses; attempt++ {
		if attempt == 1 {
			emitter.warning(activeStageID, activeStageName, "首次真实渲染或结构验收发现问题，正在进入确定性修复", []string{"delivery-validation-repair"})
		}
		emitter.retryStarted(activeStageID, activeStageName, "整包验收结果", fmt.Sprintf("开始第 %d/%d 次确定性修复与重新验收", attempt, maxPasses), attempt-1, maxPasses)
		actions, repairErr := applyOfficeProjectDeterministicRepairs(project, inspection, staged, projectDir, officecli, browser, checkpoint, checkpointPath)
		if repairErr != nil {
			return repairErr
		}
		if len(actions) == 0 {
			break
		}
		inspection, passed, err = inspectOfficeProject(checkProject, projectDir, projectDir, officecli, browser, filepath.Join(stage, ".renders"))
		if err != nil {
			return err
		}
		refinementAttempts = append(refinementAttempts, result{"pass": attempt, "actions": actions, "passedAfterRecheck": passed})
	}
	inspection["refinement"] = result{"configured": project.ContentVisualPlan != nil, "attempts": refinementAttempts, "status": map[bool]string{true: "passed", false: "unresolved"}[passed]}
	if !passed {
		validationStage.fail("真实渲染或整包验收未通过")
		return &officeProjectAcceptanceError{Operation: "project-execute", ProjectID: project.ProjectID, Inspection: inspection}
	}
	diagramInspection, diagramPassed, err := inspectProjectDiagrams(checkProject, stage, themePath, officecli, browser)
	if err != nil {
		return err
	}
	if !diagramPassed {
		validationStage.fail("图形结构或渲染验收未通过")
		return &officeProjectAcceptanceError{Operation: "project-execute", ProjectID: project.ProjectID, Inspection: diagramInspection}
	}
	validationStage.progress(len(project.Deliverables), "整包验收结果", fmt.Sprintf("%d/%d 个交付物通过真实回读与渲染验收", len(project.Deliverables), len(project.Deliverables)))
	validationStage.complete("结构、视觉、事实、表达和可编辑性验收通过", "cp-delivery-validation")
	if err := closeOfficeProjectDocuments(officecli, staged); err != nil {
		return err
	}
	force := opts["force"] == "true"
	if _, err := os.Stat(outDir); err == nil && !force {
		return fmt.Errorf("output directory already exists: %s", outDir)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	commitDir, err := os.MkdirTemp(filepath.Dir(outDir), ".office-project-commit-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(commitDir)
	outputs := []string{}
	for _, id := range project.ExecutionOrder {
		finalTarget := filepath.Join(outDir, filepath.Base(byID[id].Path))
		stagedTarget := filepath.Join(commitDir, filepath.Base(byID[id].Path))
		if err := copyFile(staged[id], stagedTarget); err != nil {
			return err
		}
		outputs = append(outputs, finalTarget)
	}
	for _, diagram := range preparedDiagrams {
		if diagram.Definition.Export == nil {
			continue
		}
		for _, artifact := range []struct{ staged, name string }{{diagram.SVGPath, diagram.Definition.Export.SVGPath}, {diagram.PDFPath, diagram.Definition.Export.PDFPath}} {
			if artifact.name == "" {
				continue
			}
			finalTarget := filepath.Join(outDir, filepath.Base(artifact.name))
			stagedTarget := filepath.Join(commitDir, filepath.Base(artifact.name))
			if err := copyFile(artifact.staged, stagedTarget); err != nil {
				return err
			}
			outputs = append(outputs, finalTarget)
		}
	}
	if err := copyDirectoryFiles(filepath.Join(stage, ".acceptance", "diagrams"), filepath.Join(commitDir, ".acceptance", "diagrams")); err != nil {
		return err
	}
	if err := copyDirectoryFiles(filepath.Join(stage, ".acceptance", "visual"), filepath.Join(commitDir, ".acceptance", "visual")); err != nil {
		return err
	}
	stagedRenderDir := filepath.Join(stage, ".renders")
	finalRenderDir := filepath.Join(outDir, ".acceptance", "renders")
	if err := copyDirectoryFiles(stagedRenderDir, filepath.Join(commitDir, ".acceptance", "renders")); err != nil {
		return err
	}
	rollbackDir, err := commitProjectDirectory(commitDir, outDir, force)
	if err != nil {
		return err
	}
	rewriteInspectionRenderPaths(inspection, stagedRenderDir, finalRenderDir)
	if err := os.RemoveAll(stage); err != nil {
		return fmt.Errorf("remove completed OfficeProject checkpoint: %w", err)
	}
	activeStageID, activeStageName = "final_delivery", "最终交付"
	finalStage := emitter.startStage(activeStageID, activeStageName, outDir, "正在确认目录级原子提交结果", "", len(outputs))
	defer finalStage.close()
	finalStage.progress(len(outputs), outDir, fmt.Sprintf("%d 个最终文件已原子提交", len(outputs)))
	finalStage.complete("全部文件已通过验收并原子提交到最终目录", "cp-final-delivery")
	emitter.taskCompleted(fmt.Sprintf("Office 完整交付包已完成，共提交 %d 个文件", len(outputs)))
	var incrementalReceipt any
	if impact != nil {
		incrementalReceipt = result{"changedInputs": impact.ChangedInputs, "affectedAgentStages": impact.AffectedAgentStages, "reusedAgentStages": impact.ReusedAgentStages, "agentStageReasons": impact.AgentStageReasons, "affectedDeliverables": impact.AffectedDeliverables, "unaffectedDeliverables": impact.UnaffectedDeliverables, "affectedDiagrams": impact.AffectedDiagrams, "reasons": impact.Reasons}
	}
	writeJSON(os.Stdout, result{"ok": true, "operation": "project-execute", "projectId": project.ProjectID, "committed": true, "passed": true, "deliveryStatus": inspection["deliveryStatus"], "outputDirectory": outDir, "outputs": outputs, "resumedDeliverables": resumedDeliverables, "rollbackAvailable": rollbackDir != "", "rollbackDirectory": rollbackDir, "enterpriseMemory": enterpriseMemoryReceipt, "visualAssets": visualAssetsReceipt, "incremental": incrementalReceipt, "inspection": inspection, "diagramInspection": diagramInspection})
	return nil
}

func closeOfficeProjectDocuments(officecli string, staged map[string]string) error {
	for _, path := range staged {
		if strings.EqualFold(filepath.Ext(path), ".pdf") {
			continue
		}
		output, err := commandCombinedOutput(officecli, "close", path, "--json")
		if err != nil {
			return fmt.Errorf("close staged Office document before commit: %s", strings.TrimSpace(output))
		}
	}
	return nil
}

func projectCheckCommand(args []string) (returnErr error) {
	opts, positional, err := parseOptions(args)
	if err != nil {
		return err
	}
	if len(positional) != 1 {
		return errors.New(commandUsage("project-check"))
	}
	project, projectPath, err := readOfficeProject(positional[0])
	if err != nil {
		return err
	}
	emitter := newAgentEventEmitter(opts, project.ProjectID, "project-check")
	emitter.taskStarted("已接收独立复验请求", "delivery_validation")
	defer func() {
		if returnErr != nil {
			emitter.taskFailed(returnErr.Error(), "delivery_validation", "真实渲染与质量验收")
		}
	}()
	emitter.emit(agentProgressEvent{Event: "task.validating", Status: "running", StageID: "delivery_validation", StageName: "真实渲染与质量验收", Summary: "正在独立回读最终目录中的 Office 与 PDF 文件"})
	validationStage := emitter.startStage("delivery_validation", "真实渲染与质量验收", "最终交付目录", "正在执行独立结构回读、逐页渲染和一致性复验", "final_delivery", len(project.Deliverables))
	defer validationStage.close()
	officecli := findOfficeCLI(opts["officecli"])
	if officecli == "" {
		return errors.New("Office document runtime was not found; install or pass --officecli")
	}
	browser := findBrowser(opts["browser"])
	renderDir := opts["render-dir"]
	if renderDir == "" {
		renderDir, err = os.MkdirTemp("", "office-project-check-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(renderDir)
	}
	projectDir := filepath.Dir(projectPath)
	sourceDir := projectDir
	enterpriseMemoryReceipt, err := verifyEnterpriseMemory(project, sourceDir)
	if err != nil {
		return err
	}
	visualAssetsReceipt, err := verifyProjectVisualAssets(project, sourceDir)
	if err != nil {
		return err
	}
	if opts["out-dir"] != "" {
		outputRoot, err := filepath.Abs(opts["out-dir"])
		if err != nil {
			return err
		}
		projectDir = outputRoot
		for index := range project.Deliverables {
			project.Deliverables[index].Path = filepath.Base(project.Deliverables[index].Path)
		}
	}
	themePath := resolveProjectPath(sourceDir, project.Brand.Definition)
	theme, err := readOfficeTheme(themePath)
	if err != nil {
		return err
	}
	if theme.ThemeID != project.Brand.ThemeID || theme.Version != project.Brand.Version {
		return errors.New("OfficeProject brand binding does not match the theme definition")
	}
	inspection, passed, err := inspectOfficeProject(project, projectDir, sourceDir, officecli, browser, renderDir)
	if err != nil {
		validationStage.fail(err.Error())
		return err
	}
	if !passed {
		validationStage.fail("独立复验未通过")
		return &officeProjectAcceptanceError{Operation: "project-check", ProjectID: project.ProjectID, Inspection: inspection}
	}
	diagramInspection, diagramPassed, err := inspectProjectDiagrams(project, projectDir, themePath, officecli, browser)
	if err != nil {
		return err
	}
	if !diagramPassed {
		validationStage.fail("图形独立复验未通过")
		return &officeProjectAcceptanceError{Operation: "project-check", ProjectID: project.ProjectID, Inspection: diagramInspection}
	}
	validationStage.progress(len(project.Deliverables), "最终交付目录", fmt.Sprintf("%d/%d 个交付物通过独立复验", len(project.Deliverables), len(project.Deliverables)))
	validationStage.complete("最终目录通过独立结构回读、真实渲染和一致性复验", "cp-independent-validation")
	emitter.taskCompleted(fmt.Sprintf("独立复验完成，共验证 %d 个交付物", len(project.Deliverables)))
	writeJSON(os.Stdout, result{"ok": true, "operation": "project-check", "projectId": project.ProjectID, "verified": true, "passed": true, "deliveryStatus": inspection["deliveryStatus"], "outputDirectory": projectDir, "enterpriseMemory": enterpriseMemoryReceipt, "visualAssets": visualAssetsReceipt, "inspection": inspection, "diagramInspection": diagramInspection})
	return nil
}

func semanticExtractCommand(args []string) error {
	opts, positional, err := parseOptions(args)
	if err != nil {
		return err
	}
	if len(positional) != 1 {
		return errors.New(commandUsage("semantic-extract"))
	}
	input, err := absoluteExistingFile(positional[0])
	if err != nil {
		return err
	}
	format := strings.TrimPrefix(strings.ToLower(filepath.Ext(input)), ".")
	var extracted string
	if format == "pdf" {
		browser := findBrowser(opts["browser"])
		if browser == "" {
			return errors.New("a supported Chromium browser is required for PDF semantic extraction")
		}
		extracted, err = extractPDFText(browser, input)
		if err == nil {
			var formText string
			formText, err = extractPDFFormText(input)
			if formText != "" {
				extracted += "\n" + formText
			}
		}
	} else if format == "docx" || format == "xlsx" || format == "pptx" {
		officecli := findOfficeCLI(opts["officecli"])
		if officecli == "" {
			return errors.New("Office document runtime was not found; install or pass --officecli")
		}
		extracted, err = extractOfficeText(officecli, input)
	} else {
		return fmt.Errorf("unsupported semantic extraction format: %s", format)
	}
	if err != nil {
		return err
	}
	extracted = normalizeSemanticText(extracted)
	hash, err := fileSHA256(input)
	if err != nil {
		return err
	}
	writeJSON(os.Stdout, result{"ok": true, "operation": "semantic-extract", "input": input, "format": format, "sha256": hash, "text": extracted})
	return nil
}

func inspectOfficeProject(project officeProject, projectDir, sourceDir, officecli, browser, renderDir string) (result, bool, error) {
	texts := map[string]string{}
	hashes := map[string]string{}
	issues := []officeProjectIssue{}
	acceptance := map[string]any{}
	changeManifests := map[string]any{}
	sources := map[string]officeProjectSource{}
	deliverables := map[string]officeProjectDeliverable{}
	for _, source := range project.Sources {
		sources[source.SourceID] = source
	}
	for _, deliverable := range project.Deliverables {
		deliverables[deliverable.DeliverableID] = deliverable
	}
	theme, err := readOfficeTheme(resolveProjectPath(sourceDir, project.Brand.Definition))
	if err != nil {
		return nil, false, err
	}
	logoHashes, err := readOfficeBrandLogoHashes(project, sourceDir)
	if err != nil {
		return nil, false, err
	}
	matchedLogos := map[string][]string{}
	for _, item := range project.Deliverables {
		path := resolveProjectPath(projectDir, item.Path)
		hash, err := fileSHA256(path)
		if err != nil {
			issues = append(issues, officeProjectIssue{Code: "artifact.unreadable", DeliverableID: item.DeliverableID, Message: err.Error()})
			continue
		}
		hashes[item.DeliverableID] = hash
		if item.Format == "pdf" {
			if browser == "" {
				issues = append(issues, officeProjectIssue{Code: "acceptance.pdf_browser_missing", DeliverableID: item.DeliverableID, Message: "a supported Chromium browser is required for PDF readback"})
				continue
			}
			if _, err := pdfcpuJSON("validate", path); err != nil {
				issues = append(issues, officeProjectIssue{Code: "acceptance.pdf_invalid", DeliverableID: item.DeliverableID, Message: err.Error()})
				continue
			}
			info, err := readPDFInfo(path, true)
			if err != nil {
				issues = append(issues, officeProjectIssue{Code: "acceptance.pdf_readback", DeliverableID: item.DeliverableID, Message: err.Error()})
				continue
			}
			text, err := extractPDFText(browser, path)
			if err != nil {
				issues = append(issues, officeProjectIssue{Code: "acceptance.pdf_text_readback", DeliverableID: item.DeliverableID, Message: err.Error()})
				continue
			}
			formText, err := extractPDFFormText(path)
			if err != nil {
				issues = append(issues, officeProjectIssue{Code: "acceptance.pdf_form_readback", DeliverableID: item.DeliverableID, Message: err.Error()})
				continue
			}
			if formText != "" {
				text += "\n" + formText
			}
			pdfFormFields, err := countPDFFormFields(path)
			if err != nil {
				issues = append(issues, officeProjectIssue{Code: "acceptance.pdf_form_readback", DeliverableID: item.DeliverableID, Message: err.Error()})
				continue
			}
			sourceContentControls := 0
			if source, found := deliverables[item.DerivedFrom]; found && source.Format == "docx" {
				sourceContentControls, err = countWordContentControls(resolveProjectPath(projectDir, source.Path))
				if err != nil {
					issues = append(issues, officeProjectIssue{Code: "acceptance.docx_form_readback", DeliverableID: item.DeliverableID, Message: err.Error()})
					continue
				}
				if containsString(item.RequiredChecks, "fillable_pdf_fields") && (sourceContentControls == 0 || pdfFormFields == 0) {
					issues = append(issues, officeProjectIssue{Code: "acceptance.fillable_pdf_fields_missing", DeliverableID: item.DeliverableID, Message: "fillable PDF was requested, but Word content controls were flattened instead of becoming AcroForm fields"})
				}
			}
			texts[item.DeliverableID] = normalizeSemanticText(text)
			pages, _ := selectedPageNumbers("", info.PageCount)
			itemRenderDir := filepath.Join(renderDir, item.DeliverableID)
			if err := os.MkdirAll(itemRenderDir, 0o755); err != nil {
				return nil, false, err
			}
			paths, err := renderPDF(path, itemRenderDir, browser, info, pages, 1.5)
			if err != nil {
				issues = append(issues, officeProjectIssue{Code: "acceptance.pdf_render", DeliverableID: item.DeliverableID, Message: err.Error()})
				continue
			}
			blank, edges, sparse, underusedLower := []int{}, []int{}, []int{}, []int{}
			for index, imagePath := range paths {
				page, err := inspectPNG(imagePath, pages[index])
				if err != nil {
					return nil, false, err
				}
				if page.Blank {
					blank = append(blank, page.Page)
				}
				if page.ContentTouchesEdge {
					edges = append(edges, page.Page)
				}
				if page.SparseLayout {
					sparse = append(sparse, page.Page)
				}
				if page.UnderusedLowerPage {
					underusedLower = append(underusedLower, page.Page)
				}
			}
			sourceFormat := ""
			if source, found := deliverables[item.DerivedFrom]; found {
				sourceFormat = source.Format
			}
			effectiveSparse := sparse
			if sourceFormat == "xlsx" {
				seen := map[int]bool{}
				effectiveSparse = []int{}
				for _, page := range append(append([]int{}, sparse...), underusedLower...) {
					if !seen[page] {
						seen[page] = true
						effectiveSparse = append(effectiveSparse, page)
					}
				}
				sort.Ints(effectiveSparse)
			}
			reportedSparse := effectiveSparse
			acceptedSparse := []int{}
			if sourceFormat == "pptx" {
				reportedSparse, acceptedSparse = partitionPresentationSparsePages(project, item.DerivedFrom, effectiveSparse)
			}
			missing := unembeddedFontRisks(info.Fonts)
			acceptance[item.DeliverableID] = result{"sha256": hash, "pageCount": info.PageCount, "blankPages": blank, "contentTouchesEdgePages": edges, "sparseLayoutPages": reportedSparse, "acceptedSparseLayoutPages": acceptedSparse, "underusedLowerPagePages": underusedLower, "unembeddedFontRisks": missing, "sourceContentControls": sourceContentControls, "pdfFormFields": pdfFormFields, "renders": paths}
			if project.AcceptancePolicy.NoBlankPages && len(blank) > 0 {
				issues = append(issues, officeProjectIssue{Code: "acceptance.blank_pages", DeliverableID: item.DeliverableID, Message: fmt.Sprintf("blank pages: %v", blank)})
			}
			if project.AcceptancePolicy.NoTextClipping && len(edges) > 0 {
				issues = append(issues, officeProjectIssue{Code: "acceptance.content_touches_edge", DeliverableID: item.DeliverableID, Message: fmt.Sprintf("pages require clipping review: %v", edges)})
			}
			if sourceFormat == "xlsx" && len(effectiveSparse) > 0 {
				issues = append(issues, officeProjectIssue{Code: "acceptance.spreadsheet_print_sparse", DeliverableID: item.DeliverableID, Message: fmt.Sprintf("spreadsheet PDF pages use too little of the printable area: %v", effectiveSparse)})
			}
			issues = append(issues, paidGradePDFLayoutIssues(project, item.DeliverableID, item.DerivedFrom, sourceFormat, info.PageCount, sparse, underusedLower)...)
			if project.AcceptancePolicy.NoMissingFonts && len(missing) > 0 {
				issues = append(issues, officeProjectIssue{Code: "acceptance.missing_fonts", DeliverableID: item.DeliverableID, Message: "unembedded font risks were found"})
			}
		} else {
			text, err := extractOfficeText(officecli, path)
			if err != nil {
				issues = append(issues, officeProjectIssue{Code: "acceptance.editable_source_open", DeliverableID: item.DeliverableID, Message: err.Error()})
				continue
			}
			texts[item.DeliverableID] = text
			themeGaps, err := officePackageThemeGaps(path, theme)
			if err != nil {
				issues = append(issues, officeProjectIssue{Code: "acceptance.brand_readback", DeliverableID: item.DeliverableID, Message: err.Error()})
			}
			if len(themeGaps) > 0 {
				issues = append(issues, officeProjectIssue{Code: "acceptance.brand_theme_mismatch", DeliverableID: item.DeliverableID, Message: "missing theme tokens: " + strings.Join(themeGaps, ", ")})
			}
			foundLogos, logoErr := officePackageMatchingAssets(path, logoHashes)
			if logoErr != nil {
				issues = append(issues, officeProjectIssue{Code: "acceptance.brand_logo_readback", DeliverableID: item.DeliverableID, Message: logoErr.Error()})
			}
			matchedLogos[item.DeliverableID] = foundLogos
			if len(logoHashes) > 0 && len(foundLogos) == 0 {
				issues = append(issues, officeProjectIssue{Code: "acceptance.brand_logo_missing", DeliverableID: item.DeliverableID, Message: "none of the source-bound logo assets were preserved"})
			}
			acceptance[item.DeliverableID] = result{"sha256": hash, "structureReadback": true, "extractedCharacters": len([]rune(text)), "themeMatched": len(themeGaps) == 0, "logoMatched": len(logoHashes) == 0 || len(foundLogos) > 0}
			if item.BaselineSourceID != "" {
				baseline := sources[item.BaselineSourceID]
				baselinePath := resolveProjectPath(sourceDir, baseline.Path)
				snapshotPath := filepath.Join(renderDir, "."+item.DeliverableID+".fidelity-snapshot.json")
				manifestPath := filepath.Join(renderDir, item.DeliverableID+".change-manifest.json")
				if output, err := commandCombinedOutput(officecli, "fidelity-snapshot", baselinePath, "--out", snapshotPath, "--json"); err != nil {
					issues = append(issues, officeProjectIssue{Code: "acceptance.fidelity_snapshot", DeliverableID: item.DeliverableID, Message: strings.TrimSpace(output)})
				} else if output, err := commandCombinedOutput(officecli, "fidelity-diff", snapshotPath, path, "--out", manifestPath, "--json"); err != nil {
					issues = append(issues, officeProjectIssue{Code: "acceptance.fidelity_loss", DeliverableID: item.DeliverableID, Message: strings.TrimSpace(output)})
				} else {
					var manifest any
					if body, readErr := os.ReadFile(manifestPath); readErr == nil && json.Unmarshal(body, &manifest) == nil {
						changeManifests[item.DeliverableID] = manifest
					}
				}
			}
		}
	}
	if len(logoHashes) > 0 && !editableDeliverablesShareLogo(project, matchedLogos) {
		issues = append(issues, officeProjectIssue{Code: "acceptance.brand_logo_inconsistent", Message: "editable deliverables do not preserve one common source-bound logo asset"})
	}
	if project.QualityPolicy != nil {
		for deliverableID, text := range texts {
			for _, phrase := range mandatoryInternalOutputMetaPhrases(text) {
				issues = append(issues, officeProjectIssue{
					Code: "quality.internal_meta_text", DeliverableID: deliverableID,
					Message: fmt.Sprintf("final content exposes internal workflow or acceptance wording: %q", phrase),
				})
			}
			for _, phrase := range project.QualityPolicy.ForbiddenOutputPhrases {
				if strings.Contains(normalizeSemanticText(text), normalizeSemanticText(phrase)) {
					issues = append(issues, officeProjectIssue{
						Code: "quality.internal_meta_text", DeliverableID: deliverableID,
						Message: fmt.Sprintf("final content exposes internal workflow or acceptance wording: %q", phrase),
					})
				}
			}
			for _, artifact := range officeExpressionArtifacts(text) {
				issues = append(issues, officeProjectIssue{
					Code: "quality.expression_artifact", DeliverableID: deliverableID,
					Message: artifact,
				})
			}
		}
	}
	if officecli != "" {
		for _, deliverable := range project.Deliverables {
			if !strings.EqualFold(filepath.Ext(deliverable.Path), ".pptx") {
				continue
			}
			geometryIssues, geometryErr := inspectOfficePresentationGeometry(officecli, resolveProjectPath(projectDir, deliverable.Path))
			if geometryErr != nil {
				issues = append(issues, officeProjectIssue{Code: "quality.visual_geometry_readback", DeliverableID: deliverable.DeliverableID, Message: geometryErr.Error()})
				continue
			}
			for _, geometryIssue := range geometryIssues {
				issues = append(issues, officeProjectIssue{Code: "quality.visual_" + geometryIssue.Code, DeliverableID: deliverable.DeliverableID,
					Message: fmt.Sprintf("slide %d: %s (%s)", geometryIssue.Page, geometryIssue.Message, strings.Join(geometryIssue.ObjectPaths, ", "))})
			}
		}
	}
	if project.QualityPolicy != nil && project.QualityPolicy.RequirePaidGradeVisuals {
		issues = append(issues, inspectPresentationSlideClaims(project, projectDir, texts)...)
		issues = append(issues, inspectPresentationVisualForms(project, projectDir, officecli)...)
		issues = append(issues, inspectPaidGradePresentationComposition(project, projectDir, officecli)...)
		issues = append(issues, inspectCommunicationDecisionDepth(project)...)
	}
	officeIssueReceipts, officeIssueFindings := inspectOfficeCLIIssues(project, projectDir, officecli)
	issues = append(issues, officeIssueFindings...)
	visualAssetReuse, visualAssetIssues := inspectProjectVisualAssetReuse(project, projectDir, sourceDir, officecli, renderDir, browser)
	issues = append(issues, visualAssetIssues...)
	observations := []officeProjectObservation{}
	for _, rule := range project.ConsistencyRules {
		authority, issue := extractProjectEndpoint(rule.Authority, texts, hashes)
		if issue != "" {
			issues = append(issues, officeProjectIssue{Code: "consistency.evidence_missing", RuleID: rule.RuleID, DeliverableID: rule.Authority.DeliverableID, Message: issue})
			continue
		}
		observations = append(observations, authority)
		for _, endpoint := range rule.Consumers {
			consumer, issue := extractProjectEndpoint(endpoint, texts, hashes)
			if issue != "" {
				issues = append(issues, officeProjectIssue{Code: "consistency.evidence_missing", RuleID: rule.RuleID, DeliverableID: endpoint.DeliverableID, Message: issue})
				continue
			}
			observations = append(observations, consumer)
			left, _ := json.Marshal(authority.Value)
			right, _ := json.Marshal(consumer.Value)
			equal, err := consistencyValuesEqual(rule.Kind, left, right)
			if err != nil {
				return nil, false, fmt.Errorf("rule %s: %w", rule.RuleID, err)
			}
			if !equal {
				code := "consistency.mismatch"
				if rule.Severity == "warning" {
					code = "consistency.warning"
				}
				issues = append(issues, officeProjectIssue{Code: code, RuleID: rule.RuleID, DeliverableID: endpoint.DeliverableID, Message: "independently extracted value does not match the authority"})
			}
		}
	}
	evidenceReceipts, evidenceObservations, evidenceIssues := inspectEvidenceBindings(project, projectDir, sourceDir, officecli, texts, hashes)
	observations = append(observations, evidenceObservations...)
	issues = append(issues, evidenceIssues...)
	sort.Slice(issues, func(i, j int) bool {
		return issues[i].Code+issues[i].RuleID+issues[i].DeliverableID < issues[j].Code+issues[j].RuleID+issues[j].DeliverableID
	})
	quality := buildDeliveryQualityAssessment(project, issues)
	deliveryStatus, _ := quality["status"].(string)
	passed := deliveryStatus != "undeliverable"
	for _, issue := range issues {
		if issue.Code != "consistency.warning" {
			passed = false
			break
		}
	}
	return result{"deliveryStatus": deliveryStatus, "quality": quality, "contentVisual": buildContentVisualAssessment(project), "visualAssetReuse": visualAssetReuse, "acceptance": acceptance, "changeManifests": changeManifests, "officeIssues": officeIssueReceipts, "evidenceChain": evidenceReceipts, "observations": observations, "issues": issues, "artifactCount": len(project.Deliverables), "verifiedArtifactCount": len(hashes), "ruleCount": len(project.ConsistencyRules), "evidenceBindingCount": len(project.EvidenceChain)}, passed, nil
}

func paidGradePDFLayoutIssues(project officeProject, pdfDeliverableID, sourceDeliverableID, sourceFormat string, pageCount int, sparse, underusedLower []int) []officeProjectIssue {
	if project.QualityPolicy == nil || !project.QualityPolicy.RequirePaidGradeVisuals {
		return nil
	}
	seen := map[int]bool{}
	pages := []int{}
	for _, page := range append(append([]int{}, sparse...), underusedLower...) {
		if !seen[page] {
			seen[page] = true
			pages = append(pages, page)
		}
	}
	sort.Ints(pages)
	switch sourceFormat {
	case "docx":
		unapproved := []int{}
		for _, page := range pages {
			if !wordLayoutAllowsSparseAppendix(project, sourceDeliverableID, page, pageCount) {
				unapproved = append(unapproved, page)
			}
		}
		if len(unapproved) > 0 {
			return []officeProjectIssue{{
				Code: "quality.document_sparse_layout", DeliverableID: pdfDeliverableID,
				Message: fmt.Sprintf("Word pages use too little of the printable area or contain a spill page: %v", unapproved),
			}}
		}
	case "pptx":
		unapproved := []int{}
		for _, page := range pages {
			if !presentationSlideAllowsSparse(project, sourceDeliverableID, page) {
				unapproved = append(unapproved, page)
			}
		}
		if len(unapproved) > 0 {
			return []officeProjectIssue{{
				Code: "quality.presentation_sparse_layout", DeliverableID: pdfDeliverableID,
				Message: fmt.Sprintf("presentation pages use too little of the available canvas: %v", unapproved),
			}}
		}
	}
	return nil
}

func wordLayoutAllowsSparseAppendix(project officeProject, deliverableID string, page, pageCount int) bool {
	if project.ContentVisualPlan == nil || pageCount < 1 || page != pageCount {
		return false
	}
	for _, layout := range project.ContentVisualPlan.Layouts {
		if layout.DeliverableID != deliverableID || !strings.EqualFold(layout.Format, "docx") {
			continue
		}
		for _, block := range layout.Blocks {
			if block.AllowSparse && block.Kind == "appendix" && strings.Contains(strings.ToLower(block.LayoutRole), "appendix") && len(block.AssetRefs) > 0 && block.VisualForm == "image" {
				return true
			}
		}
	}
	return false
}

func presentationSlideAllowsSparse(project officeProject, deliverableID string, slideNumber int) bool {
	if project.ContentVisualPlan == nil {
		return false
	}
	for _, layout := range project.ContentVisualPlan.Layouts {
		if layout.DeliverableID != deliverableID || layout.Format != "pptx" {
			continue
		}
		for _, slide := range layout.Slides {
			if slide.SlideNumber == slideNumber {
				if !slide.AllowSparse {
					return false
				}
				return slide.Role == "cover" || (slide.Role == "appendix" && slide.VisualForm == "image" && len(slide.AssetRefs) > 0)
			}
		}
	}
	return false
}

func partitionPresentationSparsePages(project officeProject, deliverableID string, pages []int) ([]int, []int) {
	blocking := []int{}
	accepted := []int{}
	for _, page := range pages {
		if presentationSlideAllowsSparse(project, deliverableID, page) {
			accepted = append(accepted, page)
		} else {
			blocking = append(blocking, page)
		}
	}
	return blocking, accepted
}

func inspectPresentationSlideClaims(project officeProject, projectDir string, texts map[string]string) []officeProjectIssue {
	if project.ContentVisualPlan == nil {
		return nil
	}
	deliverables := map[string]officeProjectDeliverable{}
	for _, deliverable := range project.Deliverables {
		deliverables[deliverable.DeliverableID] = deliverable
	}
	issues := []officeProjectIssue{}
	for _, layout := range project.ContentVisualPlan.Layouts {
		if layout.Format != "pptx" {
			continue
		}
		deliverable, found := deliverables[layout.DeliverableID]
		if !found {
			continue
		}
		slideTexts, err := extractPptxSlideTexts(resolveProjectPath(projectDir, deliverable.Path))
		if err != nil {
			issues = append(issues, officeProjectIssue{Code: "quality.presentation_claim_readback", DeliverableID: layout.DeliverableID, Message: err.Error()})
			continue
		}
		if len(slideTexts) != len(layout.Slides) {
			issues = append(issues, officeProjectIssue{Code: "quality.presentation_slide_count", DeliverableID: layout.DeliverableID, Message: fmt.Sprintf("planned %d slide claims but generated %d slides", len(layout.Slides), len(slideTexts))})
		}
		derivedPDFText := ""
		for _, candidate := range project.Deliverables {
			if candidate.Format == "pdf" && candidate.DerivedFrom == layout.DeliverableID {
				derivedPDFText = texts[candidate.DeliverableID]
				break
			}
		}
		for _, claim := range layout.Slides {
			if claim.SlideNumber > len(slideTexts) {
				continue
			}
			conclusion := normalizeSemanticText(claim.Conclusion)
			if !strings.Contains(normalizeSemanticText(slideTexts[claim.SlideNumber-1]), conclusion) {
				issues = append(issues, officeProjectIssue{Code: "quality.presentation_conclusion_missing", DeliverableID: layout.DeliverableID, Message: fmt.Sprintf("slide %d does not visibly contain its planned business conclusion", claim.SlideNumber)})
			}
			if derivedPDFText != "" && !strings.Contains(normalizeSemanticText(derivedPDFText), conclusion) {
				issues = append(issues, officeProjectIssue{Code: "quality.presentation_pdf_conclusion_missing", DeliverableID: layout.DeliverableID, Message: fmt.Sprintf("derived PDF does not preserve the business conclusion from slide %d", claim.SlideNumber)})
			}
		}
	}
	return issues
}

func extractPptxSlideTexts(path string) ([]string, error) {
	archive, err := zip.OpenReader(path)
	if err != nil {
		return nil, err
	}
	defer archive.Close()
	type indexedSlide struct {
		index int
		text  string
	}
	pattern := regexp.MustCompile(`^ppt/slides/slide([1-9][0-9]*)\.xml$`)
	slides := []indexedSlide{}
	for _, entry := range archive.File {
		match := pattern.FindStringSubmatch(strings.ToLower(entry.Name))
		if match == nil {
			continue
		}
		index, _ := strconv.Atoi(match[1])
		reader, openErr := entry.Open()
		if openErr != nil {
			return nil, openErr
		}
		decoder := xml.NewDecoder(io.LimitReader(reader, 16*1024*1024))
		values := []string{}
		textDepth := 0
		for {
			token, tokenErr := decoder.Token()
			if errors.Is(tokenErr, io.EOF) {
				break
			}
			if tokenErr != nil {
				_ = reader.Close()
				return nil, fmt.Errorf("PowerPoint slide text readback failed for %s: %w", entry.Name, tokenErr)
			}
			switch typed := token.(type) {
			case xml.StartElement:
				if typed.Name.Local == "t" {
					textDepth++
				}
			case xml.EndElement:
				if typed.Name.Local == "t" && textDepth > 0 {
					textDepth--
				}
			case xml.CharData:
				if textDepth > 0 && strings.TrimSpace(string(typed)) != "" {
					values = append(values, string(typed))
				}
			}
		}
		if closeErr := reader.Close(); closeErr != nil {
			return nil, closeErr
		}
		slides = append(slides, indexedSlide{index: index, text: strings.Join(values, " ")})
	}
	sort.Slice(slides, func(i, j int) bool { return slides[i].index < slides[j].index })
	texts := make([]string, 0, len(slides))
	for _, slide := range slides {
		texts = append(texts, slide.text)
	}
	return texts, nil
}

func extractOfficeText(officecli, path string) (string, error) {
	// OfficeCLI keeps a process-local document session for read operations. Close
	// it on every path so temporary OfficeProject files are not left locked on
	// Windows and the atomic staging directory can be removed.
	defer func() { _, _ = commandCombinedOutput(officecli, "close", path, "--json") }()
	isWord := strings.EqualFold(filepath.Ext(path), ".docx")
	arguments := []string{"view", path, "text", "--json"}
	if isWord {
		// The compact Word text view intentionally summarizes tables as
		// "[Table:N rows]". Project acceptance needs the actual cell values,
		// so use the structured body tree for independent readback.
		arguments = []string{"get", path, "/body", "--depth", "12", "--json"}
	}
	output, err := commandCombinedOutput(officecli, arguments...)
	if err != nil {
		return "", fmt.Errorf("Office structure readback failed: %s", strings.TrimSpace(output))
	}
	var document any
	if err := json.Unmarshal([]byte(output), &document); err != nil {
		return "", fmt.Errorf("Office structure JSON was invalid: %w", err)
	}
	values := []string{}
	if isWord {
		collectOfficeNodeText(document, &values)
	} else {
		collectJSONScalars(document, &values)
	}
	return normalizeSemanticText(strings.Join(values, "\n")), nil
}

func collectOfficeNodeText(value any, output *[]string) {
	switch typed := value.(type) {
	case map[string]any:
		if text, ok := typed["text"].(string); ok && strings.TrimSpace(text) != "" {
			*output = append(*output, text)
			return
		}
		if children, ok := typed["children"]; ok {
			collectOfficeNodeText(children, output)
			return
		}
		for _, child := range typed {
			collectOfficeNodeText(child, output)
		}
	case []any:
		for _, child := range typed {
			collectOfficeNodeText(child, output)
		}
	}
}

func extractPDFFormText(path string) (string, error) {
	body, err := pdfcpuJSON("form", "list", "--json", path)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "no form available") {
			return "", nil
		}
		return "", fmt.Errorf("PDF form readback failed: %w", err)
	}
	var document any
	if err := json.Unmarshal([]byte(body), &document); err != nil {
		return "", fmt.Errorf("PDF form field JSON was invalid: %w", err)
	}
	values := []string{}
	collectPDFFormValues(document, &values)
	sort.Strings(values)
	return strings.Join(values, "\n"), nil
}

func countPDFFormFields(path string) (int, error) {
	body, err := pdfcpuJSON("form", "list", "--json", path)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "no form available") {
			return 0, nil
		}
		return 0, fmt.Errorf("PDF form field count failed: %w", err)
	}
	var document any
	if err := json.Unmarshal([]byte(body), &document); err != nil {
		return 0, fmt.Errorf("PDF form field JSON was invalid: %w", err)
	}
	return countNamedPDFFormFields(document), nil
}

func countNamedPDFFormFields(value any) int {
	count := 0
	switch typed := value.(type) {
	case map[string]any:
		if name, ok := typed["name"].(string); ok && strings.TrimSpace(name) != "" {
			_, hasPage := typed["page"]
			_, hasPages := typed["pages"]
			if hasPage || hasPages {
				count++
			}
		}
		for _, child := range typed {
			count += countNamedPDFFormFields(child)
		}
	case []any:
		for _, child := range typed {
			count += countNamedPDFFormFields(child)
		}
	}
	return count
}

func countWordContentControls(path string) (int, error) {
	archive, err := zip.OpenReader(path)
	if err != nil {
		return 0, fmt.Errorf("Word content-control package could not be opened: %w", err)
	}
	defer archive.Close()
	for _, entry := range archive.File {
		if entry.Name != "word/document.xml" {
			continue
		}
		reader, err := entry.Open()
		if err != nil {
			return 0, err
		}
		decoder := xml.NewDecoder(reader)
		count := 0
		for {
			token, tokenErr := decoder.Token()
			if tokenErr == io.EOF {
				break
			}
			if tokenErr != nil {
				_ = reader.Close()
				return 0, fmt.Errorf("Word content-control XML was invalid: %w", tokenErr)
			}
			if start, ok := token.(xml.StartElement); ok && start.Name.Local == "sdt" {
				count++
			}
		}
		_ = reader.Close()
		return count, nil
	}
	return 0, errors.New("Word document.xml was missing")
}

func collectPDFFormValues(value any, output *[]string) {
	switch typed := value.(type) {
	case map[string]any:
		name, hasName := typed["name"].(string)
		fieldValue, hasValue := typed["value"].(string)
		if hasName && hasValue && strings.TrimSpace(name) != "" && strings.TrimSpace(fieldValue) != "" {
			*output = append(*output, name+"="+fieldValue)
		}
		for _, child := range typed {
			collectPDFFormValues(child, output)
		}
	case []any:
		for _, child := range typed {
			collectPDFFormValues(child, output)
		}
	}
}

func normalizeSemanticText(text string) string {
	text = norm.NFKC.String(strings.ReplaceAll(text, "\u00a0", " "))
	// Chromium PDF text extraction can surface simplified Chinese glyphs as
	// visually equivalent CJK radicals or traditional glyph variants. NFKC
	// intentionally leaves these unchanged, so normalize the variants observed
	// in rendered Office/PDF readback before applying signed consistency rules.
	text = strings.NewReplacer(
		"⻓", "长",
		"⻛", "风",
		"⻔", "门",
		"戶", "户",
	).Replace(text)
	text = consistencyWhitespace.ReplaceAllString(strings.TrimSpace(text), " ")
	runes := []rune(text)
	output := make([]rune, 0, len(runes))
	for index, value := range runes {
		if value == ' ' && index > 0 && index+1 < len(runes) {
			previous, next := runes[index-1], runes[index+1]
			if unicode.Is(unicode.Han, previous) || unicode.Is(unicode.Han, next) || unicode.IsPunct(previous) || unicode.IsPunct(next) {
				continue
			}
		}
		output = append(output, value)
	}
	return string(output)
}

var internalOutputMetaPhrases = []string{
	"office delivery",
	"智能交付",
	"完整交付方案",
	"完整交付数据看板",
	"完整交付报告",
	"完整交付说明",
	"交付说明",
	"打印范围:",
	"打印范围：",
	"分页验收",
	"渲染与结构回读",
	"回读与一致性验收",
}

var repeatedPunctuationPattern = regexp.MustCompile(`[。！？；，]{2,}|[。！？；，][,.!?;]|[,.!?;][。！？；，]`)
var awkwardMetricBreakPattern = regexp.MustCompile(`(?:达到|提升至|降至)[\t ]*\r?\n[\t ]*[0-9]`)
var isolatedPunctuationLinePattern = regexp.MustCompile(`(?m)^[\t ]*[。！？；，、,.!?;][\t ]*$`)

func officeExpressionArtifacts(text string) []string {
	issues := []string{}
	if match := repeatedPunctuationPattern.FindString(text); match != "" {
		issues = append(issues, fmt.Sprintf("final content contains repeated or joined punctuation: %q", match))
	}
	if match := awkwardMetricBreakPattern.FindString(text); match != "" {
		issues = append(issues, fmt.Sprintf("final content breaks a metric away from its qualifier: %q", match))
	}
	if match := isolatedPunctuationLinePattern.FindString(text); match != "" {
		issues = append(issues, fmt.Sprintf("final content contains an isolated punctuation line: %q", strings.TrimSpace(match)))
	}
	return issues
}

func mandatoryInternalOutputMetaPhrases(text string) []string {
	normalized := strings.ToLower(normalizeSemanticText(text))
	matches := []string{}
	for _, phrase := range internalOutputMetaPhrases {
		if strings.Contains(normalized, strings.ToLower(normalizeSemanticText(phrase))) {
			matches = append(matches, phrase)
		}
	}
	return matches
}

func collectJSONScalars(value any, output *[]string) {
	switch typed := value.(type) {
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			collectJSONScalars(typed[key], output)
		}
	case []any:
		for _, child := range typed {
			collectJSONScalars(child, output)
		}
	case string:
		if strings.TrimSpace(typed) != "" {
			*output = append(*output, typed)
		}
	case float64:
		*output = append(*output, strconv.FormatFloat(typed, 'f', -1, 64))
	case bool:
		*output = append(*output, strconv.FormatBool(typed))
	}
}

func extractProjectEndpoint(endpoint officeProjectEndpoint, texts, hashes map[string]string) (officeProjectObservation, string) {
	text, found := texts[endpoint.DeliverableID]
	if !found {
		return officeProjectObservation{}, "deliverable text could not be independently read"
	}
	pattern, _ := regexp.Compile(endpoint.Pattern)
	match := pattern.FindStringSubmatch(text)
	if len(match) == 0 {
		return officeProjectObservation{}, "extraction pattern did not match the readback text"
	}
	value := match[0]
	if len(match) == 2 {
		value = match[1]
	}
	return officeProjectObservation{DeliverableID: endpoint.DeliverableID, Pattern: endpoint.Pattern, Value: value, SHA256: hashes[endpoint.DeliverableID]}, ""
}

func themeApplyCommand(args []string) error {
	opts, positional, err := parseOptions(args)
	if err != nil {
		return err
	}
	if len(positional) != 1 || opts["theme"] == "" {
		return errors.New(commandUsage("theme-apply"))
	}
	document, err := absoluteExistingFile(positional[0])
	if err != nil {
		return err
	}
	officecli := findOfficeCLI(opts["officecli"])
	if officecli == "" {
		return errors.New("Office document runtime was not found; install or pass --officecli")
	}
	if err := applyThemeToDocument(document, opts["theme"], officecli); err != nil {
		return err
	}
	writeJSON(os.Stdout, result{"ok": true, "operation": "theme-apply", "document": document, "theme": opts["theme"]})
	return nil
}

func applyThemeToDocument(document, themePath, officecli string) error {
	theme, err := readOfficeTheme(themePath)
	if err != nil {
		return err
	}
	requiredColors := []string{"dk1", "dk2", "lt1", "lt2", "accent1", "accent2", "accent3", "accent4", "accent5", "accent6", "hlink", "folHlink"}
	requiredFonts := []string{"majorLatin", "majorEastAsia", "minorLatin", "minorEastAsia"}
	args := []string{"set", document, "/"}
	for _, key := range requiredColors {
		value := strings.TrimPrefix(theme.Colors[key], "#")
		args = append(args, "--prop", "theme.color."+key+"=#"+strings.ToUpper(value))
	}
	fontProps := map[string]string{"majorLatin": "theme.font.major.latin", "majorEastAsia": "theme.font.major.eastAsia", "minorLatin": "theme.font.minor.latin", "minorEastAsia": "theme.font.minor.eastAsia"}
	for _, key := range requiredFonts {
		args = append(args, "--prop", fontProps[key]+"="+theme.Fonts[key])
	}
	output, err := commandCombinedOutput(officecli, args...)
	if err != nil {
		return fmt.Errorf("Office theme update failed: %s", strings.TrimSpace(output))
	}
	if output, err := commandCombinedOutput(officecli, "validate", document, "--json"); err != nil {
		return fmt.Errorf("themed Office document failed validation: %s", strings.TrimSpace(output))
	}
	return nil
}

func readOfficeTheme(themePath string) (officeTheme, error) {
	absoluteTheme, err := absoluteExistingFile(themePath)
	if err != nil {
		return officeTheme{}, err
	}
	body, err := os.ReadFile(absoluteTheme)
	if err != nil {
		return officeTheme{}, err
	}
	decoder := json.NewDecoder(strings.NewReader(string(body)))
	decoder.DisallowUnknownFields()
	var theme officeTheme
	if err := decoder.Decode(&theme); err != nil {
		return officeTheme{}, fmt.Errorf("invalid Office theme: %w", err)
	}
	if theme.SchemaVersion != 1 || !officeProjectIDPattern.MatchString(theme.ThemeID) || theme.Version == "" || theme.DisplayName == "" {
		return officeTheme{}, errors.New("Office theme identity is incomplete")
	}
	requiredColors := []string{"dk1", "dk2", "lt1", "lt2", "accent1", "accent2", "accent3", "accent4", "accent5", "accent6", "hlink", "folHlink"}
	requiredFonts := []string{"majorLatin", "majorEastAsia", "minorLatin", "minorEastAsia"}
	for _, key := range requiredColors {
		value := strings.TrimPrefix(theme.Colors[key], "#")
		if matched, _ := regexp.MatchString(`^[0-9A-Fa-f]{6}$`, value); !matched {
			return officeTheme{}, fmt.Errorf("theme color %s is invalid", key)
		}
	}
	for _, key := range requiredFonts {
		if strings.TrimSpace(theme.Fonts[key]) == "" {
			return officeTheme{}, fmt.Errorf("theme font %s is missing", key)
		}
	}
	return theme, nil
}

func projectMergeData(project officeProject, record map[string]any) map[string]any {
	data := map[string]any{"project.title": project.Title, "project.revision": project.Revision, "project.locale": project.Locale}
	for _, fact := range project.Facts {
		var value any
		if json.Unmarshal(fact.Value, &value) == nil {
			if fact.Display != "" {
				value = fact.Display
			}
			data[fact.Key] = value
			data["fact."+fact.FactID] = value
		}
	}
	for key, value := range record {
		data[key] = value
	}
	return data
}

// officeProjectFactComparisonValue keeps one fact authoritative without
// confusing its machine value with its presentation. Numeric evidence is
// compared against the raw value (so percentages and chart values retain
// exact arithmetic semantics); text-like evidence is compared against the
// visible display string when one was explicitly supplied.
func officeProjectFactComparisonValue(fact officeProjectFact, kind string) json.RawMessage {
	if fact.Display == "" || (kind != "exact_text" && kind != "date" && kind != "narrative") {
		return fact.Value
	}
	display, err := json.Marshal(fact.Display)
	if err != nil {
		return fact.Value
	}
	return display
}

func resolveProjectPath(root, path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(root, filepath.FromSlash(path))
}

func verifyProjectVisualAssets(project officeProject, projectDir string) (result, error) {
	if len(project.VisualAssets) == 0 {
		return result{"configured": false, "count": 0}, nil
	}
	root, err := filepath.Abs(projectDir)
	if err != nil {
		return nil, err
	}
	approved := 0
	normalized := 0
	variants := 0
	for _, asset := range project.VisualAssets {
		path := resolveProjectPath(root, asset.Path)
		relative, err := filepath.Rel(root, path)
		if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			return nil, fmt.Errorf("visual asset %s escapes the OfficeProject directory", asset.AssetID)
		}
		actual, err := fileSHA256(path)
		if err != nil || actual != asset.SHA256 {
			return nil, fmt.Errorf("visual asset %s failed integrity verification", asset.AssetID)
		}
		if asset.NormalizedPath != "" {
			normalizedPath := resolveProjectPath(root, asset.NormalizedPath)
			normalizedRelative, err := filepath.Rel(root, normalizedPath)
			if err != nil || normalizedRelative == ".." || strings.HasPrefix(normalizedRelative, ".."+string(filepath.Separator)) {
				return nil, fmt.Errorf("visual asset %s normalized copy escapes the OfficeProject directory", asset.AssetID)
			}
			normalizedHash, err := fileSHA256(normalizedPath)
			if err != nil || normalizedHash != asset.NormalizedSHA256 {
				return nil, fmt.Errorf("visual asset %s normalized copy failed integrity verification", asset.AssetID)
			}
			normalized++
		}
		for _, variant := range asset.Variants {
			variantPath := resolveProjectPath(root, variant.Path)
			variantRelative, err := filepath.Rel(root, variantPath)
			if err != nil || variantRelative == ".." || strings.HasPrefix(variantRelative, ".."+string(filepath.Separator)) {
				return nil, fmt.Errorf("visual asset %s variant %s escapes the OfficeProject directory", asset.AssetID, variant.VariantID)
			}
			variantHash, err := fileSHA256(variantPath)
			if err != nil || variantHash != variant.SHA256 {
				return nil, fmt.Errorf("visual asset %s variant %s failed integrity verification", asset.AssetID, variant.VariantID)
			}
			variants++
		}
		if asset.ApprovalStatus == "approved" {
			approved++
		}
	}
	return result{"configured": true, "count": len(project.VisualAssets), "approvedCount": approved, "normalizedCount": normalized, "variantCount": variants}, nil
}

func inspectProjectVisualAssetReuse(project officeProject, deliverableDir, assetDir string, options ...string) (result, []officeProjectIssue) {
	if project.ContentVisualPlan == nil || len(project.VisualAssets) == 0 {
		return result{"configured": false, "deliverables": []result{}}, nil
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
		expected := map[string]bool{}
		for _, block := range layout.Blocks {
			for _, assetID := range block.AssetRefs {
				expected[assetID] = true
			}
		}
		for _, slide := range layout.Slides {
			for _, assetID := range slide.AssetRefs {
				expected[assetID] = true
			}
		}
		if len(expected) == 0 {
			continue
		}
		deliverable, found := deliverables[layout.DeliverableID]
		if !found {
			continue
		}
		mediaHashes, err := officePackageMediaHashes(resolveProjectPath(deliverableDir, deliverable.Path))
		if err != nil {
			issues = append(issues, officeProjectIssue{Code: "quality.visual_asset_readback", DeliverableID: layout.DeliverableID, Message: err.Error()})
			continue
		}
		reused := []string{}
		missing := []string{}
		for assetID := range expected {
			asset := assets[assetID]
			matched := mediaHashes[asset.SHA256]
			if asset.NormalizedSHA256 != "" {
				matched = matched || mediaHashes[asset.NormalizedSHA256]
			}
			for _, variant := range asset.Variants {
				matched = matched || mediaHashes[variant.SHA256]
			}
			if matched {
				reused = append(reused, assetID)
			} else {
				missing = append(missing, assetID)
				issues = append(issues, officeProjectIssue{Code: "quality.visual_asset_missing", DeliverableID: layout.DeliverableID, Message: fmt.Sprintf("planned local visual asset %s is not embedded in the editable deliverable", assetID)})
			}
		}
		sort.Strings(reused)
		sort.Strings(missing)
		receipts = append(receipts, result{"deliverableId": layout.DeliverableID, "expected": len(expected), "reused": reused, "missing": missing})
	}
	officecli, renderDir := "", ""
	if len(options) > 0 {
		officecli = options[0]
	}
	if len(options) > 1 {
		renderDir = options[1]
	}
	browser := ""
	if len(options) > 2 {
		browser = options[2]
	}
	layoutReadback, layoutIssues := inspectOfficeVisualPlacements(project, deliverableDir, assetDir, officecli, renderDir, browser)
	issues = append(issues, layoutIssues...)
	return result{"configured": true, "deliverables": receipts, "layoutReadback": layoutReadback}, issues
}

func officePackageMediaHashes(path string) (map[string]bool, error) {
	archive, err := zip.OpenReader(path)
	if err != nil {
		return nil, fmt.Errorf("open editable deliverable for visual-asset readback: %w", err)
	}
	defer archive.Close()
	hashes := map[string]bool{}
	for _, entry := range archive.File {
		name := strings.ReplaceAll(entry.Name, "\\", "/")
		lowered := strings.ToLower(name)
		if entry.FileInfo().IsDir() || !(strings.HasPrefix(lowered, "media/") || strings.Contains(lowered, "/media/")) {
			continue
		}
		stream, err := entry.Open()
		if err != nil {
			return nil, err
		}
		digest := sha256.New()
		_, copyErr := io.Copy(digest, stream)
		closeErr := stream.Close()
		if copyErr != nil {
			return nil, copyErr
		}
		if closeErr != nil {
			return nil, closeErr
		}
		hashes[hex.EncodeToString(digest.Sum(nil))] = true
	}
	return hashes, nil
}

func containsFormat(items []officeProjectDeliverable, format string) bool {
	for _, item := range items {
		if item.Format == format {
			return true
		}
	}
	return false
}

func copyDirectoryFiles(source, destination string) error {
	if _, err := os.Stat(source); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	return filepath.WalkDir(source, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		target := filepath.Join(destination, relative)
		if entry.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("acceptance render is not a regular file: %s", path)
		}
		return copyFile(path, target)
	})
}

func commitProjectDirectory(staged, target string, force bool) (string, error) {
	backup := target + ".rollback"
	if _, err := os.Stat(target); err == nil {
		if !force {
			return "", fmt.Errorf("output directory already exists: %s", target)
		}
		if _, backupErr := os.Stat(backup); backupErr == nil {
			return "", fmt.Errorf("rollback directory already exists; preserve or use project-rollback before another forced update: %s", backup)
		} else if !errors.Is(backupErr, os.ErrNotExist) {
			return "", backupErr
		}
		if err := os.Rename(target, backup); err != nil {
			return "", fmt.Errorf("stage existing output directory: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err := os.Rename(staged, target); err != nil {
		if _, backupErr := os.Stat(backup); backupErr == nil {
			_ = os.Rename(backup, target)
		}
		return "", fmt.Errorf("commit OfficeProject output directory: %w", err)
	}
	if _, err := os.Stat(backup); err == nil {
		return backup, nil
	}
	return "", nil
}

func rewriteInspectionRenderPaths(inspection result, oldRoot, newRoot string) {
	acceptance, ok := inspection["acceptance"].(map[string]any)
	if !ok {
		return
	}
	for _, raw := range acceptance {
		details, ok := raw.(result)
		if !ok {
			continue
		}
		renders, ok := details["renders"].([]string)
		if !ok {
			continue
		}
		for index, path := range renders {
			relative, err := filepath.Rel(oldRoot, path)
			if err == nil {
				renders[index] = filepath.Join(newRoot, relative)
			}
		}
		details["renders"] = renders
	}
}

type markItDownReceipt struct {
	SchemaVersion  int    `json:"schemaVersion"`
	SkillVersion   string `json:"skillVersion"`
	RuntimeVersion string `json:"runtimeVersion"`
	Status         string `json:"status"`
	BatchOutcome   string `json:"batchOutcome"`
	Items          []struct {
		Source       string `json:"source"`
		Output       string `json:"output"`
		Outcome      string `json:"outcome"`
		SourceKind   string `json:"sourceKind"`
		SourceURI    string `json:"sourceUri"`
		SnapshotPath string `json:"snapshotPath"`
		SourceSHA256 string `json:"sourceSha256"`
		OutputSHA256 string `json:"outputSha256"`
		SourceFormat string `json:"sourceFormat"`
		SourceTitle  string `json:"sourceTitle"`
	} `json:"items"`
}

func resolveMarkItDownFile(receiptPath, candidate string) (string, error) {
	if strings.TrimSpace(candidate) == "" {
		return "", errors.New("file path is empty")
	}
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(filepath.Dir(receiptPath), candidate)
	}
	return absoluteExistingFile(candidate)
}

func markItDownSourceTitle(itemSource, configured string, index int) string {
	if title := strings.TrimSpace(configured); title != "" {
		return title
	}
	candidate := itemSource
	if parsed, err := url.Parse(itemSource); err == nil && parsed.Scheme != "" {
		candidate = parsed.Path
	}
	candidate = strings.ReplaceAll(candidate, "!", "/")
	title := strings.TrimSuffix(filepath.Base(candidate), filepath.Ext(candidate))
	if title == "" || title == "." {
		return fmt.Sprintf("来源 %d", index+1)
	}
	return title
}

func markItDownSourceFormat(configured, path string) string {
	if format := strings.Trim(strings.ToLower(configured), " ."); format != "" {
		return format
	}
	if path != "" {
		return normalizedProjectSourceFormat(path)
	}
	return "url"
}

func projectImportMarkItDownCommand(args []string) error {
	opts, positional, err := parseOptions(args)
	if err != nil {
		return err
	}
	if len(positional) != 1 || opts["out"] == "" {
		return errors.New(commandUsage("project-import-markitdown"))
	}
	receiptPath, err := absoluteExistingFile(positional[0])
	if err != nil {
		return err
	}
	body, err := os.ReadFile(receiptPath)
	if err != nil {
		return err
	}
	decoder := json.NewDecoder(strings.NewReader(string(body)))
	var receipt markItDownReceipt
	if err := decoder.Decode(&receipt); err != nil {
		return fmt.Errorf("invalid MarkItDown receipt: %w", err)
	}
	if receipt.Status != "completed" {
		return errors.New("MarkItDown receipt is not completed")
	}
	if receipt.SchemaVersion >= 2 && receipt.BatchOutcome != "committed" && receipt.BatchOutcome != "partial" && receipt.BatchOutcome != "not-applied" {
		return errors.New("MarkItDown receipt has no terminal batch outcome")
	}
	sources := []officeProjectSource{}
	for index, item := range receipt.Items {
		if item.Outcome != "committed" {
			continue
		}
		markdownPath, err := resolveMarkItDownFile(receiptPath, item.Output)
		if err != nil {
			return fmt.Errorf("MarkItDown output is unavailable: %w", err)
		}
		markdownHash, err := fileSHA256(markdownPath)
		if err != nil {
			return err
		}
		if item.OutputSHA256 != "" && !strings.EqualFold(item.OutputSHA256, markdownHash) {
			return fmt.Errorf("MarkItDown output integrity verification failed: %s", item.Output)
		}
		sourcePath := ""
		if item.SnapshotPath != "" {
			sourcePath, err = resolveMarkItDownFile(receiptPath, item.SnapshotPath)
			if err != nil {
				return fmt.Errorf("MarkItDown source snapshot is unavailable: %w", err)
			}
		} else if parsed, parseErr := url.Parse(item.Source); parseErr != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			sourcePath, err = resolveMarkItDownFile(receiptPath, item.Source)
			if err != nil {
				return fmt.Errorf("MarkItDown source is unavailable: %w", err)
			}
		}
		sourceHash := markdownHash
		if sourcePath != "" {
			sourceHash, err = fileSHA256(sourcePath)
			if err != nil {
				return err
			}
			if item.SourceSHA256 != "" && !strings.EqualFold(item.SourceSHA256, sourceHash) {
				return fmt.Errorf("MarkItDown source integrity verification failed: %s", item.Source)
			}
		}
		markdown, err := os.ReadFile(markdownPath)
		if err != nil {
			return err
		}
		sections, tables := summarizeMarkdown(string(markdown))
		origin := item.SourceURI
		if origin == "" {
			origin = item.Source
		}
		sources = append(sources, officeProjectSource{
			SourceID: fmt.Sprintf("source-%03d", index+1), Path: sourcePath, SHA256: sourceHash,
			Format: markItDownSourceFormat(item.SourceFormat, sourcePath), Title: markItDownSourceTitle(item.Source, item.SourceTitle, index),
			MarkdownPath: markdownPath, OutputSHA256: markdownHash, Origin: origin, SourceKind: item.SourceKind,
			Sections: sections, Tables: tables,
		})
	}
	if len(sources) == 0 {
		return errors.New("MarkItDown receipt contains no committed source")
	}
	project := officeProject{SchemaVersion: 1, ProjectID: "imported-office-project", Title: "待命名的 Office 交付项目", Locale: "zh-CN", Revision: "1", Goal: officeProjectGoal{Instruction: "根据已转换的结构化材料创建 Office 交付物。", TargetFormats: []string{"docx"}}, Sources: sources, Facts: []officeProjectFact{}, Brand: officeProjectBrand{ThemeID: "business-blue", Version: "1.0.0", Definition: "assets/themes/v1/business-blue.json"}, Templates: []officeProjectTemplate{}, Records: []officeProjectRecord{}, Deliverables: []officeProjectDeliverable{{DeliverableID: "report", Format: "docx", Path: "report.docx", Purpose: "整合已摄取材料的可编辑报告", SourceRefs: sourceIDs(sources), RequiredChecks: []string{"editable_source_open"}}}, ConsistencyRules: []officeProjectRule{}, ExecutionOrder: []string{"report"}, AcceptancePolicy: officeAcceptancePolicy{EditableSourceOpen: true, PDFRenderReadback: false, NoBlankPages: false, NoTextClipping: false, NoMissingFonts: false, CrossFileConsistency: false}, ImportProvenance: []officeImportProvenance{{Kind: "markitdown.batch-receipt", ReceiptPath: receiptPath, SkillVersion: receipt.SkillVersion, RuntimeVersion: receipt.RuntimeVersion, ImportedAt: time.Now().UTC().Format(time.RFC3339)}}}
	setMarkItDownProjectPhase(&project.Goal, "intake")
	out, err := filepath.Abs(opts["out"])
	if err != nil {
		return err
	}
	if err := refuseExisting(out, opts["force"] == "true"); err != nil {
		return err
	}
	encoded, err := json.MarshalIndent(project, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	if err := os.WriteFile(out, encoded, 0o600); err != nil {
		return err
	}
	writeJSON(os.Stdout, result{"ok": true, "operation": "project-import-markitdown", "output": out, "sourceCount": len(sources), "sectionCount": countSections(sources), "tableCount": countTables(sources)})
	return nil
}

func summarizeMarkdown(markdown string) ([]officeProjectSection, []officeProjectTable) {
	lines := strings.Split(strings.ReplaceAll(markdown, "\r\n", "\n"), "\n")
	sections := []officeProjectSection{}
	tables := []officeProjectTable{}
	for index, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") {
			heading := strings.TrimSpace(strings.TrimLeft(trimmed, "#"))
			if heading != "" && len(sections) < 100 {
				summary := ""
				for next := index + 1; next < len(lines) && next <= index+4; next++ {
					if candidate := strings.TrimSpace(lines[next]); candidate != "" && !strings.HasPrefix(candidate, "#") {
						summary = candidate
						break
					}
				}
				if summary == "" {
					summary = heading
				}
				sections = append(sections, officeProjectSection{Heading: heading, Summary: summary, Location: fmt.Sprintf("line:%d", index+1), Confidence: 0.9})
			}
		}
		if strings.HasPrefix(trimmed, "|") && strings.Count(trimmed, "|") >= 2 && index+1 < len(lines) && strings.Contains(lines[index+1], "---") && len(tables) < 50 {
			columns := []string{}
			for _, cell := range strings.Split(strings.Trim(trimmed, "|"), "|") {
				if value := strings.TrimSpace(cell); value != "" {
					columns = append(columns, value)
				}
			}
			rows := 0
			for next := index + 2; next < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[next]), "|"); next++ {
				rows++
			}
			tables = append(tables, officeProjectTable{Name: fmt.Sprintf("table-%d", len(tables)+1), Location: fmt.Sprintf("line:%d", index+1), Columns: columns, RowCount: rows, Summary: "从 MarkItDown 输出识别的结构化表格", Confidence: 0.85})
		}
	}
	return sections, tables
}

func sourceIDs(sources []officeProjectSource) []string {
	ids := make([]string, len(sources))
	for index, source := range sources {
		ids[index] = source.SourceID
	}
	return ids
}
func countSections(sources []officeProjectSource) int {
	count := 0
	for _, source := range sources {
		count += len(source.Sections)
	}
	return count
}
func countTables(sources []officeProjectSource) int {
	count := 0
	for _, source := range sources {
		count += len(source.Tables)
	}
	return count
}

func normalizedProjectSourceFormat(path string) string {
	extension := strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), ".")
	switch extension {
	case "docx", "xlsx", "pptx", "pdf", "csv", "txt":
		return extension
	case "png", "jpg", "jpeg", "webp", "gif", "bmp", "tif", "tiff":
		return "image"
	default:
		return "other"
	}
}
