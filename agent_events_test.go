package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestAgentEventStreamReportsRealCountsWithoutPercentages(t *testing.T) {
	var output bytes.Buffer
	emitter := &agentEventEmitter{
		enabled: true, taskID: "task-test", operation: "project-execute",
		startedAt: time.Now().UTC(), writer: &output,
	}
	emitter.taskStarted("开始", "office_production")
	stage := emitter.startStage("office_production", "Word、Excel、PPT 差异化制作", "report.docx", "正在生成", "delivery_validation", 3)
	stage.progress(2, "dashboard.xlsx", "已完成两个可编辑文件")
	stage.complete("三个文件均已完成", "cp-office-production")
	emitter.taskCompleted("完成")

	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) != 5 {
		t.Fatalf("expected five JSONL events, got %d: %s", len(lines), output.String())
	}
	var progress map[string]any
	if err := json.Unmarshal([]byte(lines[2]), &progress); err != nil {
		t.Fatal(err)
	}
	if progress["event"] != "stage.progress" || progress["completedItems"] != float64(2) || progress["totalItems"] != float64(3) {
		t.Fatalf("progress event does not expose real item counts: %#v", progress)
	}
	if _, found := progress["percent"]; found {
		t.Fatalf("event protocol must not expose a fabricated percentage: %#v", progress)
	}
}

func TestRetryEventReportsAttemptBudgetWithoutFabricatedPercentage(t *testing.T) {
	var output bytes.Buffer
	emitter := &agentEventEmitter{
		enabled: true, taskID: "task-retry", operation: "project-execute",
		startedAt: time.Now().UTC(), writer: &output,
	}
	emitter.retryStarted("delivery_validation", "真实渲染与质量验收", "presentation.pptx", "重新构图后复验", 1, 3)
	var event map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(output.Bytes()), &event); err != nil {
		t.Fatal(err)
	}
	if event["event"] != "retry.started" || event["completedItems"] != float64(1) || event["totalItems"] != float64(3) {
		t.Fatalf("retry event does not expose the real attempt budget: %#v", event)
	}
	if _, found := event["percent"]; found {
		t.Fatalf("retry event must not expose a fabricated percentage: %#v", event)
	}
}

func TestAgentProductionRequiresAllEditorArtifactsInDependencyOrder(t *testing.T) {
	project := minimalOfficeProjectForTest()
	version := 1
	project.Goal.AgentProductionVersion = &version
	project.AgentProduction = completeAgentProductionForTest("auto")
	if err := validateOfficeProject(project); err != nil {
		t.Fatalf("complete agent production contract should validate: %v", err)
	}
	project.AgentProduction.Stages = project.AgentProduction.Stages[1:]
	if err := validateOfficeProject(project); err == nil || !strings.Contains(err.Error(), "material_parse") {
		t.Fatalf("missing first production stage must fail clearly, got %v", err)
	}
}

func TestDeliveryAgentProductionRequiresRuntimeCheckpointProvenance(t *testing.T) {
	project := minimalOfficeProjectForTest()
	version := 1
	project.Goal.AgentProductionVersion = &version
	project.AgentProduction = completeAgentProductionForTest("auto")
	project.AgentProduction.Provenance = nil
	if err := validateOfficeProject(project); err == nil || !strings.Contains(err.Error(), "requires runtime-generated or packaged-example provenance") {
		t.Fatalf("unprovenanced artifacts must not pass validation: %v", err)
	}
	project.AgentProduction.Provenance = &officeAgentProductionProvenance{
		RunID: "ap-0123456789abcdef0123456789abcdef", CreationMode: "packaged_example",
		StartedAt: "2026-09-02T01:00:00Z", CompletedAt: "2026-09-02T01:05:00Z", AsOfDate: "2026-09-02",
		InputProjectSHA256: strings.Repeat("1", 64), CheckpointChainSHA256: strings.Repeat("2", 64),
	}
	if err := validateOfficeProject(project); err != nil {
		t.Fatalf("packaged examples should remain structurally inspectable: %v", err)
	}
	if err := validateRuntimeAgentProductionForExecution(project); err == nil || !strings.Contains(err.Error(), "packaged examples") {
		t.Fatalf("packaged examples must not execute as live production: %v", err)
	}
}

func TestAgentProductionAcceptsVerifiableRuntimeCreationProvenance(t *testing.T) {
	project := minimalOfficeProjectForTest()
	version := 1
	project.Goal.AgentProductionVersion = &version
	project.AgentProduction = completeAgentProductionForTest("auto")
	project.AgentProduction.Provenance.Generator = "office-agent-production"
	project.AgentProduction.Provenance.SourceMaterialSHA256 = strings.Repeat("3", 64)
	project.AgentProduction.Provenance.GeneratedAt = "2026-09-02T01:05:00Z"
	if err := validateOfficeProject(project); err != nil {
		t.Fatalf("verifiable runtime creation provenance should validate: %v", err)
	}
	project.AgentProduction.Provenance.Generator = "untrusted-generator"
	if err := validateOfficeProject(project); err == nil || !strings.Contains(err.Error(), "generator is invalid") {
		t.Fatalf("unexpected provenance generator must fail clearly: %v", err)
	}
}

func TestAgentProductionRejectsStaleFactEditorLedger(t *testing.T) {
	project := minimalOfficeProjectForTest()
	version := 1
	project.Goal.AgentProductionVersion = &version
	project.Facts[0].Display = "CNY 13.60M"
	project.AgentProduction = completeAgentProductionForTest("auto")
	for index := range project.AgentProduction.Stages {
		if project.AgentProduction.Stages[index].StageID == "fact_editor" {
			project.AgentProduction.Stages[index].Result = json.RawMessage(`{"kind":"fact_ledger","facts":[{"factId":"revenue","displayValue":"CNY 12.80M"}]}`)
			break
		}
	}
	if err := validateOfficeProject(project); err == nil || !strings.Contains(err.Error(), "fact_editor is stale") {
		t.Fatalf("a changed project fact must invalidate the staged fact ledger: %v", err)
	}
}

func TestReviewModePausesAtProfessionalContentAndPersistsApproval(t *testing.T) {
	project := minimalOfficeProjectForTest()
	project.AgentProduction = completeAgentProductionForTest("review")
	checkpoint := &officeProjectExecutionCheckpoint{ApprovedReviews: map[string]bool{}}
	review := pendingAgentProductionReview(project, "review", checkpoint)
	if review == nil || review.StageID != "professional_content" || review.CheckpointID != "cp-professional_content" {
		t.Fatalf("review mode did not pause at the first product checkpoint: %#v", review)
	}
	applyApprovedReviewOptions(checkpoint, review.CheckpointID)
	review = pendingAgentProductionReview(project, "review", checkpoint)
	if review == nil || review.StageID != "visual_direction" {
		t.Fatalf("approved content checkpoint should resume at visual direction: %#v", review)
	}
}

func TestReviewEventProjectionStopsAtPendingCheckpointAndResumesAfterApproval(t *testing.T) {
	production := completeAgentProductionForTest("review")
	checkpoint := &officeProjectExecutionCheckpoint{ApprovedReviews: map[string]bool{}}
	var output bytes.Buffer
	emitter := &agentEventEmitter{enabled: true, taskID: "task-review", operation: "project-execute", startedAt: time.Now().UTC(), writer: &output}
	emitAgentProductionArtifacts(emitter, production, checkpoint, "professional_content")
	if strings.Contains(output.String(), "正在复核已形成的阶段产物") || !strings.Contains(output.String(), "运行时逐阶段创建") {
		t.Fatalf("execution projection must identify the runtime-created checkpoint source: %s", output.String())
	}
	if strings.Contains(output.String(), `"stageId":"narrative_script"`) {
		t.Fatalf("stages after a pending review checkpoint must not be presented as completed: %s", output.String())
	}
	if !strings.Contains(output.String(), `"stageId":"professional_content"`) {
		t.Fatalf("pending checkpoint artifact must be visible before pausing: %s", output.String())
	}

	output.Reset()
	checkpoint.ApprovedReviews["cp-professional_content"] = true
	emitAgentProductionArtifacts(emitter, production, checkpoint, "visual_direction")
	if strings.Contains(output.String(), `"stageId":"professional_content"`) || !strings.Contains(output.String(), `"stageId":"narrative_script"`) || !strings.Contains(output.String(), `"stageId":"visual_direction"`) {
		t.Fatalf("resume must continue after the approved checkpoint and stop at the next review: %s", output.String())
	}
}

func TestHighRiskReviewOnlyPausesForUnresolvedHighRisk(t *testing.T) {
	project := minimalOfficeProjectForTest()
	project.AgentProduction = completeAgentProductionForTest("high-risk-review")
	checkpoint := &officeProjectExecutionCheckpoint{ApprovedReviews: map[string]bool{}}
	if review := pendingAgentProductionReview(project, "high-risk-review", checkpoint); review != nil {
		t.Fatalf("high-risk-review should auto-continue without a high risk: %#v", review)
	}
	project.AgentProduction.Risks = []officeAgentProductionRisk{{
		RiskCode: "brand-uncertain", Severity: "high", Summary: "品牌方向尚未确认",
		StageID: "visual_direction", Resolved: false,
	}}
	review := pendingAgentProductionReview(project, "high-risk-review", checkpoint)
	if review == nil || review.StageID != "visual_direction" || len(review.RiskCodes) != 1 {
		t.Fatalf("unresolved high risk should pause at its owning stage: %#v", review)
	}
}

func TestAgentProductionImpactReusesUnaffectedUpstreamStages(t *testing.T) {
	previous := completeAgentProductionForTest("auto")
	current := completeAgentProductionForTest("auto")
	for index := range previous.Stages {
		if previous.Stages[index].StageID == "business_editor" {
			previous.Stages[index].FactRefs = []string{"headline-metric"}
			current.Stages[index].FactRefs = []string{"headline-metric"}
		}
	}
	affected, reused, reasons := calculateAgentProductionImpact(previous, current, map[string]bool{"fact:headline-metric": true})
	if strings.Join(reused, ",") != "material_parse,fact_editor" {
		t.Fatalf("unaffected upstream stages should be reused, got %v", reused)
	}
	if len(affected) != len(requiredAgentProductionStages)-2 || affected[0] != "business_editor" || affected[len(affected)-1] != "storyboard" {
		t.Fatalf("changed fact should invalidate its owning stage and downstream closure, got %v", affected)
	}
	if !agentStageContains(reasons["business_editor"], "fact:headline-metric") || !agentStageContains(reasons["decision_editor"], "agent-stage:business_editor") {
		t.Fatalf("agent stage impact reasons are incomplete: %#v", reasons)
	}
}

func completeAgentProductionForTest(mode string) *officeAgentProduction {
	production := &officeAgentProduction{
		SchemaVersion: 1, ReviewMode: mode,
		Provenance: &officeAgentProductionProvenance{
			RunID: "ap-0123456789abcdef0123456789abcdef", CreationMode: "runtime_generated",
			StartedAt: "2026-09-02T01:00:00Z", CompletedAt: "2026-09-02T01:05:00Z",
			AsOfDate:           "2026-09-02",
			InputProjectSHA256: strings.Repeat("1", 64), CheckpointChainSHA256: strings.Repeat("2", 64),
		},
	}
	for index, stageID := range requiredAgentProductionStages {
		stage := officeAgentProductionStage{
			StageID: stageID, StageName: agentProductionStageNames[stageID], Status: "completed",
			ArtifactID: "artifact-" + stageID, ArtifactKind: agentProductionResultKinds[stageID],
			Summary: stageID + " completed", Result: agentResultForTest(stageID),
		}
		if index > 0 {
			stage.DependsOn = []string{requiredAgentProductionStages[index-1]}
		}
		production.Stages = append(production.Stages, stage)
	}
	return production
}

func agentResultForTest(stageID string) json.RawMessage {
	kind := agentProductionResultKinds[stageID]
	if stageID == "visual_direction" {
		return json.RawMessage(`{"kind":"art_direction","tone":["clear"],"concept":"evidence to action","visualMetaphor":"signal","compositionStyle":"editorial","gridSystem":"12-column","typographyScale":["title","body"],"spacingSystem":["8","16"],"colorSemantics":{"primary":"conclusion"},"chartLanguage":"direct labels","shapeLanguage":"semantic","imageLanguage":"evidence only","iconLanguage":"consistent","density":"balanced"}`)
	}
	collection := agentProductionResultCollections[stageID]
	return json.RawMessage(fmt.Sprintf(`{"kind":%q,%q:[{"id":"verified"}]}`, kind, collection))
}
