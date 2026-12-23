package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

var agentProductionRunIDPattern = regexp.MustCompile(`^ap-[0-9a-f]{32}$`)

var requiredAgentProductionStages = []string{
	"material_parse",
	"fact_editor",
	"business_editor",
	"decision_editor",
	"structure_editor",
	"expression_editor",
	"execution_editor",
	"professional_content",
	"narrative_script",
	"visual_direction",
	"storyboard",
}

var agentProductionStageNames = map[string]string{
	"material_parse":       "材料解析与事实提取",
	"fact_editor":          "事实编辑",
	"business_editor":      "业务编辑",
	"decision_editor":      "决策编辑",
	"structure_editor":     "结构编辑",
	"expression_editor":    "表达编辑",
	"execution_editor":     "执行编辑",
	"professional_content": "专业内容稿",
	"narrative_script":     "整套叙事脚本",
	"visual_direction":     "视觉创意方向",
	"storyboard":           "页面故事板",
	"asset_production":     "图表、图形和图片资产",
	"office_production":    "Word、Excel、PPT 差异化制作",
	"pdf_derivation":       "PDF 派生",
	"delivery_validation":  "真实渲染与质量验收",
	"final_delivery":       "最终交付",
}

var agentProductionResultKinds = map[string]string{
	"material_parse": "material_analysis", "fact_editor": "fact_ledger", "business_editor": "claim_map",
	"decision_editor": "decision_brief", "structure_editor": "narrative_map", "expression_editor": "copy_deck",
	"execution_editor": "action_contract", "professional_content": "professional_content",
	"narrative_script": "narrative_script", "visual_direction": "art_direction", "storyboard": "storyboard",
}

var agentProductionResultCollections = map[string]string{
	"material_parse": "inventory", "fact_editor": "facts", "business_editor": "claims",
	"decision_editor": "decisions", "structure_editor": "nodes", "expression_editor": "copy",
	"execution_editor": "actions", "professional_content": "sections", "narrative_script": "tasks",
	"storyboard": "pages",
}

type officeAgentProduction struct {
	SchemaVersion int                              `json:"schemaVersion"`
	ReviewMode    string                           `json:"reviewMode"`
	Provenance    *officeAgentProductionProvenance `json:"provenance,omitempty"`
	Stages        []officeAgentProductionStage     `json:"stages"`
	Risks         []officeAgentProductionRisk      `json:"risks,omitempty"`
}

type officeAgentProductionProvenance struct {
	RunID                 string `json:"runId"`
	CreationMode          string `json:"creationMode"`
	ArtifactSource        string `json:"artifactSource,omitempty"`
	Generator             string `json:"generator,omitempty"`
	SourceMaterialSHA256  string `json:"sourceMaterialHash,omitempty"`
	GeneratedAt           string `json:"generatedAt,omitempty"`
	StartedAt             string `json:"startedAt"`
	CompletedAt           string `json:"completedAt"`
	AsOfDate              string `json:"asOfDate"`
	InputProjectSHA256    string `json:"inputProjectSha256"`
	CheckpointChainSHA256 string `json:"checkpointChainSha256"`
}

type officeAgentProductionStage struct {
	StageID              string          `json:"stageId"`
	StageName            string          `json:"stageName"`
	Status               string          `json:"status"`
	ArtifactID           string          `json:"artifactId"`
	ArtifactKind         string          `json:"artifactKind"`
	Summary              string          `json:"summary"`
	Result               json.RawMessage `json:"result"`
	FactRefs             []string        `json:"factRefs,omitempty"`
	DependsOn            []string        `json:"dependsOn,omitempty"`
	NeedsUserReview      bool            `json:"needsUserReview,omitempty"`
	RiskCodes            []string        `json:"riskCodes,omitempty"`
	SourceMaterialSHA256 string          `json:"sourceMaterialHash,omitempty"`
	CreatedAt            string          `json:"createdAt,omitempty"`
}

type officeAgentProductionRisk struct {
	RiskCode string   `json:"riskCode"`
	Severity string   `json:"severity"`
	Summary  string   `json:"summary"`
	StageID  string   `json:"stageId"`
	FactRefs []string `json:"factRefs,omitempty"`
	Resolved bool     `json:"resolved"`
}

type officeProjectReviewRequiredError struct {
	ProjectID    string
	ReviewMode   string
	StageID      string
	StageName    string
	CheckpointID string
	Summary      string
	RiskCodes    []string
}

func (err *officeProjectReviewRequiredError) Error() string {
	return fmt.Sprintf("OfficeProject paused for review at %s (%s)", err.StageName, err.CheckpointID)
}

func validateAgentProduction(project officeProject, factIDs map[string]bool) error {
	production := project.AgentProduction
	if production == nil {
		return nil
	}
	if production.SchemaVersion != 1 {
		return errors.New("OfficeProject agentProduction requires schemaVersion 1")
	}
	if production.ReviewMode != "auto" && production.ReviewMode != "review" && production.ReviewMode != "high-risk-review" {
		return errors.New("OfficeProject agentProduction reviewMode must be auto, review or high-risk-review")
	}
	if project.Goal.AgentReviewMode != "" && production.ReviewMode != project.Goal.AgentReviewMode {
		return errors.New("OfficeProject agentProduction reviewMode must match goal.agentReviewMode")
	}
	provenance := production.Provenance
	if provenance == nil || (provenance.CreationMode != "runtime_generated" && provenance.CreationMode != "packaged_example") {
		return errors.New("OfficeProject agentProduction requires runtime-generated or packaged-example provenance")
	}
	{
		if !agentProductionRunIDPattern.MatchString(provenance.RunID) ||
			!sha256Pattern.MatchString(provenance.InputProjectSHA256) ||
			!sha256Pattern.MatchString(provenance.CheckpointChainSHA256) {
			return errors.New("OfficeProject agentProduction provenance hashes or runId are invalid")
		}
		startedAt, startedErr := time.Parse(time.RFC3339, provenance.StartedAt)
		completedAt, completedErr := time.Parse(time.RFC3339, provenance.CompletedAt)
		_, asOfErr := time.Parse("2006-01-02", provenance.AsOfDate)
		if startedErr != nil || completedErr != nil || asOfErr != nil || completedAt.Before(startedAt) {
			return errors.New("OfficeProject agentProduction provenance timestamps are invalid")
		}
		if provenance.Generator != "" && provenance.Generator != "office-agent-production" {
			return errors.New("OfficeProject agentProduction provenance generator is invalid")
		}
		if provenance.SourceMaterialSHA256 != "" && !sha256Pattern.MatchString(provenance.SourceMaterialSHA256) {
			return errors.New("OfficeProject agentProduction provenance source material hash is invalid")
		}
		if provenance.ArtifactSource != "" && provenance.ArtifactSource != "agent-created" && provenance.ArtifactSource != "fixture-replay" {
			return errors.New("OfficeProject agentProduction provenance artifactSource is invalid")
		}
		if provenance.GeneratedAt != "" {
			generatedAt, generatedErr := time.Parse(time.RFC3339, provenance.GeneratedAt)
			if generatedErr != nil || generatedAt.Before(startedAt) || generatedAt.After(completedAt) {
				return errors.New("OfficeProject agentProduction provenance generatedAt is invalid")
			}
		}
	}
	stages := map[string]officeAgentProductionStage{}
	artifacts := map[string]bool{}
	for _, stage := range production.Stages {
		name := agentProductionStageNames[stage.StageID]
		if name == "" || stages[stage.StageID].StageID != "" || !officeProjectIDPattern.MatchString(stage.ArtifactID) || artifacts[stage.ArtifactID] {
			return fmt.Errorf("OfficeProject agentProduction has an invalid or duplicate stage/artifact: %s", stage.StageID)
		}
		if stage.StageName != name || stage.Status != "completed" || stage.ArtifactKind != agentProductionResultKinds[stage.StageID] || strings.TrimSpace(stage.Summary) == "" || len(stage.Result) == 0 || string(stage.Result) == "null" {
			return fmt.Errorf("OfficeProject agentProduction stage is incomplete: %s", stage.StageID)
		}
		var resultValue map[string]json.RawMessage
		if json.Unmarshal(stage.Result, &resultValue) != nil {
			return fmt.Errorf("OfficeProject agentProduction stage result is invalid JSON: %s", stage.StageID)
		}
		var resultKind string
		if json.Unmarshal(resultValue["kind"], &resultKind) != nil || resultKind != agentProductionResultKinds[stage.StageID] {
			return fmt.Errorf("OfficeProject agentProduction stage %s result kind must be %s", stage.StageID, agentProductionResultKinds[stage.StageID])
		}
		if collection := agentProductionResultCollections[stage.StageID]; collection != "" {
			var items []json.RawMessage
			if json.Unmarshal(resultValue[collection], &items) != nil || len(items) == 0 {
				return fmt.Errorf("OfficeProject agentProduction stage %s result requires non-empty %s", stage.StageID, collection)
			}
		}
		if stage.StageID == "visual_direction" {
			for _, key := range []string{"tone", "concept", "visualMetaphor", "compositionStyle", "gridSystem", "typographyScale", "spacingSystem", "colorSemantics", "chartLanguage", "shapeLanguage", "imageLanguage", "iconLanguage", "density"} {
				if len(resultValue[key]) == 0 || string(resultValue[key]) == "null" {
					return fmt.Errorf("OfficeProject art direction requires %s", key)
				}
			}
		}
		for _, factID := range stage.FactRefs {
			if !factIDs[factID] {
				return fmt.Errorf("OfficeProject agentProduction stage %s references an unknown fact: %s", stage.StageID, factID)
			}
		}
		if provenance.ArtifactSource == "agent-created" {
			createdAt, createdErr := time.Parse(time.RFC3339, stage.CreatedAt)
			startedAt, _ := time.Parse(time.RFC3339, provenance.StartedAt)
			completedAt, _ := time.Parse(time.RFC3339, provenance.CompletedAt)
			if stage.SourceMaterialSHA256 != provenance.SourceMaterialSHA256 || createdErr != nil || createdAt.Before(startedAt) || createdAt.After(completedAt) {
				return fmt.Errorf("OfficeProject agentProduction stage %s lacks active-material creation provenance", stage.StageID)
			}
		}
		stages[stage.StageID] = stage
		artifacts[stage.ArtifactID] = true
	}
	for index, stageID := range requiredAgentProductionStages {
		stage := stages[stageID]
		if stage.StageID == "" {
			return fmt.Errorf("OfficeProject agentProduction is missing required stage: %s", stageID)
		}
		if index > 0 && !agentStageContains(stage.DependsOn, requiredAgentProductionStages[index-1]) {
			return fmt.Errorf("OfficeProject agentProduction stage %s must depend on %s", stageID, requiredAgentProductionStages[index-1])
		}
	}
	if factStage := stages["fact_editor"]; factStage.StageID != "" {
		var ledger struct {
			Facts []struct {
				FactID       string `json:"factId"`
				DisplayValue string `json:"displayValue"`
			} `json:"facts"`
		}
		if err := json.Unmarshal(factStage.Result, &ledger); err != nil {
			return errors.New("OfficeProject fact-editor ledger could not be decoded")
		}
		projectDisplays := map[string]string{}
		for _, fact := range project.Facts {
			projectDisplays[fact.FactID] = strings.TrimSpace(fact.Display)
		}
		for _, fact := range ledger.Facts {
			if expected, exists := projectDisplays[fact.FactID]; exists && expected != "" && strings.TrimSpace(fact.DisplayValue) != expected {
				return fmt.Errorf("OfficeProject agentProduction fact_editor is stale for fact %s; invalidate that stage and regenerate downstream artifacts", fact.FactID)
			}
		}
	}
	knownRisks := map[string]bool{}
	for _, risk := range production.Risks {
		if !officeProjectIDPattern.MatchString(risk.RiskCode) || knownRisks[risk.RiskCode] || stages[risk.StageID].StageID == "" || strings.TrimSpace(risk.Summary) == "" {
			return fmt.Errorf("OfficeProject agentProduction has an invalid or duplicate risk: %s", risk.RiskCode)
		}
		if risk.Severity != "warning" && risk.Severity != "high" {
			return fmt.Errorf("OfficeProject agentProduction risk %s has invalid severity", risk.RiskCode)
		}
		for _, factID := range risk.FactRefs {
			if !factIDs[factID] {
				return fmt.Errorf("OfficeProject agentProduction risk %s references an unknown fact", risk.RiskCode)
			}
		}
		knownRisks[risk.RiskCode] = true
	}
	return nil
}

func validateRuntimeAgentProductionForExecution(project officeProject) error {
	if project.AgentProduction == nil || project.AgentProduction.Provenance == nil || project.AgentProduction.Provenance.CreationMode != "runtime_generated" {
		return errors.New("OfficeProject execution requires a runtime-generated Agent production checkpoint chain; packaged examples must be recreated stage by stage")
	}
	return nil
}

func registerAgentProductionCheckpoints(project officeProject, checkpoint *officeProjectExecutionCheckpoint, projectHash, reviewMode, stopStageID string) error {
	if project.AgentProduction == nil {
		return nil
	}
	if checkpoint.Stages == nil {
		checkpoint.Stages = map[string]officeProjectStageCheckpoint{}
	}
	configHash := sha256Hex([]byte("agent-production-v1\nreview-mode=" + reviewMode))
	previousHash := projectHash
	for _, stage := range project.AgentProduction.Stages {
		artifactHash := sha256Hex(stage.Result)
		existing := checkpoint.Stages[stage.StageID]
		if existing.StageID != "" && (existing.InputSHA256 != previousHash || existing.ConfigSHA256 != configHash || existing.ArtifactSHA256 != artifactHash || existing.Status != "completed") {
			return fmt.Errorf("OfficeProject stage checkpoint failed integrity verification: %s; rerun with --restart=true", stage.StageID)
		}
		checkpoint.Stages[stage.StageID] = officeProjectStageCheckpoint{
			StageID: stage.StageID, InputSHA256: previousHash, ConfigSHA256: configHash,
			ArtifactSHA256: artifactHash, Status: "completed",
		}
		previousHash = artifactHash
		if stopStageID != "" && stage.StageID == stopStageID {
			break
		}
	}
	return nil
}

func emitAgentProductionArtifacts(emitter *agentEventEmitter, production *officeAgentProduction, checkpoint *officeProjectExecutionCheckpoint, stopStageID string) {
	if production == nil {
		return
	}
	startIndex := 0
	if checkpoint != nil {
		for _, reviewStageID := range []string{"professional_content", "visual_direction", "storyboard"} {
			if !checkpoint.ApprovedReviews["cp-"+reviewStageID] {
				break
			}
			for index, stage := range production.Stages {
				if stage.StageID == reviewStageID {
					startIndex = index + 1
					break
				}
			}
		}
	}
	for index := startIndex; index < len(production.Stages); index++ {
		stage := production.Stages[index]
		next := "office_production"
		if index+1 < len(production.Stages) {
			next = production.Stages[index+1].StageID
		}
		checkpointID := "cp-" + stage.StageID
		started := emitter.startStage(stage.StageID, stage.StageName, stage.ArtifactKind, "正在加载运行时逐阶段创建的 checkpoint 成果并执行交付复核", next, 1)
		started.progress(1, stage.ArtifactKind, stage.Summary)
		started.complete(stage.Summary, checkpointID)
		emitter.artifactReady(stage.StageID, stage.StageName, stage.ArtifactKind, stage.Summary, checkpointID, next)
		if len(stage.RiskCodes) > 0 {
			emitter.warning(stage.StageID, stage.StageName, stage.Summary, stage.RiskCodes)
		}
		if stage.StageID == stopStageID {
			break
		}
	}
}

func applyApprovedReviewOptions(checkpoint *officeProjectExecutionCheckpoint, value string) {
	if checkpoint.ApprovedReviews == nil {
		checkpoint.ApprovedReviews = map[string]bool{}
	}
	for _, checkpointID := range strings.Split(value, ",") {
		checkpointID = strings.TrimSpace(checkpointID)
		if checkpointID != "" {
			checkpoint.ApprovedReviews[checkpointID] = true
		}
	}
}

func pendingAgentProductionReview(project officeProject, mode string, checkpoint *officeProjectExecutionCheckpoint) *officeProjectReviewRequiredError {
	if project.AgentProduction == nil || mode == "auto" {
		return nil
	}
	reviewStages := []string{"professional_content", "visual_direction", "storyboard"}
	byID := map[string]officeAgentProductionStage{}
	for _, stage := range project.AgentProduction.Stages {
		byID[stage.StageID] = stage
	}
	highRisks := map[string][]officeAgentProductionRisk{}
	for _, risk := range project.AgentProduction.Risks {
		if risk.Severity == "high" && !risk.Resolved {
			highRisks[risk.StageID] = append(highRisks[risk.StageID], risk)
		}
	}
	for _, stageID := range reviewStages {
		stage := byID[stageID]
		checkpointID := "cp-" + stageID
		if checkpoint.ApprovedReviews[checkpointID] {
			continue
		}
		risks := highRisks[stageID]
		needsReview := mode == "review" || stage.NeedsUserReview || len(risks) > 0
		if mode == "high-risk-review" && len(risks) == 0 && !stage.NeedsUserReview {
			needsReview = false
		}
		if !needsReview {
			continue
		}
		riskCodes := append([]string{}, stage.RiskCodes...)
		for _, risk := range risks {
			riskCodes = append(riskCodes, risk.RiskCode)
		}
		sort.Strings(riskCodes)
		return &officeProjectReviewRequiredError{
			ProjectID: project.ProjectID, ReviewMode: mode, StageID: stageID,
			StageName: stage.StageName, CheckpointID: checkpointID,
			Summary: stage.Summary, RiskCodes: riskCodes,
		}
	}
	return nil
}

func calculateAgentProductionImpact(previous, current *officeAgentProduction, changedInputs map[string]bool) (affected, unaffected []string, reasons map[string][]string) {
	reasons = map[string][]string{}
	if current == nil {
		return affected, unaffected, reasons
	}
	affectedSet := map[string]bool{}
	previousStages := map[string]officeAgentProductionStage{}
	if previous != nil {
		for _, stage := range previous.Stages {
			previousStages[stage.StageID] = stage
		}
	}
	for _, stage := range current.Stages {
		before, found := previousStages[stage.StageID]
		if previous == nil || !found || !jsonEquivalent(before, stage) {
			affectedSet[stage.StageID] = true
			reasons[stage.StageID] = append(reasons[stage.StageID], "agent-stage:contract")
		}
		for _, factID := range stage.FactRefs {
			key := "fact:" + factID
			if changedInputs[key] {
				affectedSet[stage.StageID] = true
				reasons[stage.StageID] = append(reasons[stage.StageID], key)
			}
		}
	}
	for key := range changedInputs {
		switch {
		case strings.HasPrefix(key, "source:"):
			affectedSet["material_parse"] = true
			reasons["material_parse"] = append(reasons["material_parse"], key)
		case strings.HasPrefix(key, "brand:"):
			affectedSet["visual_direction"] = true
			reasons["visual_direction"] = append(reasons["visual_direction"], key)
		case strings.HasPrefix(key, "communication:"):
			affectedSet["decision_editor"] = true
			reasons["decision_editor"] = append(reasons["decision_editor"], key)
		case strings.HasPrefix(key, "enterprise_memory:"):
			affectedSet["business_editor"] = true
			reasons["business_editor"] = append(reasons["business_editor"], key)
		}
	}
	for changedNow := true; changedNow; {
		changedNow = false
		for _, stage := range current.Stages {
			if affectedSet[stage.StageID] {
				continue
			}
			for _, dependency := range stage.DependsOn {
				if affectedSet[dependency] {
					affectedSet[stage.StageID] = true
					reasons[stage.StageID] = append(reasons[stage.StageID], "agent-stage:"+dependency)
					changedNow = true
					break
				}
			}
		}
	}
	for _, stage := range current.Stages {
		if affectedSet[stage.StageID] {
			affected = append(affected, stage.StageID)
		} else {
			unaffected = append(unaffected, stage.StageID)
		}
	}
	return affected, unaffected, reasons
}

func sha256Hex(value []byte) string {
	digest := sha256.Sum256(value)
	return hex.EncodeToString(digest[:])
}

func agentStageContains(values []string, expected string) bool {
	for _, value := range values {
		if value == expected {
			return true
		}
	}
	return false
}
