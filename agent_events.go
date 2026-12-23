package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	agentEventProtocolVersion = 1
	defaultHeartbeatInterval  = 20 * time.Second
)

type agentProgressEvent struct {
	ProtocolVersion int      `json:"protocolVersion"`
	Event           string   `json:"event"`
	TaskID          string   `json:"taskId"`
	Operation       string   `json:"operation,omitempty"`
	StageID         string   `json:"stageId,omitempty"`
	StageName       string   `json:"stageName,omitempty"`
	Status          string   `json:"status,omitempty"`
	CompletedItems  *int     `json:"completedItems,omitempty"`
	TotalItems      *int     `json:"totalItems,omitempty"`
	CurrentArtifact string   `json:"currentArtifact,omitempty"`
	Summary         string   `json:"summary,omitempty"`
	CheckpointID    string   `json:"checkpointId,omitempty"`
	ElapsedSeconds  float64  `json:"elapsedSeconds"`
	NextStage       string   `json:"nextStage,omitempty"`
	NeedsUserReview bool     `json:"needsUserReview"`
	RiskCodes       []string `json:"riskCodes,omitempty"`
	Sequence        int64    `json:"sequence"`
	Timestamp       string   `json:"timestamp"`
}

type agentEventEmitter struct {
	enabled   bool
	taskID    string
	operation string
	startedAt time.Time
	writer    io.Writer
	mu        sync.Mutex
	sequence  int64
}

func newAgentEventEmitter(opts map[string]string, taskID, operation string) *agentEventEmitter {
	enabled := opts["events-jsonl"] == "true" || envEnabled("OFFICE_AGENT_EVENTS")
	if configured := strings.TrimSpace(opts["task-id"]); configured != "" {
		taskID = configured
	}
	if strings.TrimSpace(taskID) == "" {
		taskID = fmt.Sprintf("%s-%d", strings.ReplaceAll(operation, "_", "-"), time.Now().UnixNano())
	}
	return &agentEventEmitter{
		enabled: enabled, taskID: taskID, operation: operation,
		startedAt: time.Now().UTC(), writer: os.Stderr,
	}
}

func envEnabled(name string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(name))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func (emitter *agentEventEmitter) emit(event agentProgressEvent) {
	if emitter == nil || !emitter.enabled {
		return
	}
	emitter.mu.Lock()
	defer emitter.mu.Unlock()
	emitter.sequence++
	event.ProtocolVersion = agentEventProtocolVersion
	event.TaskID = emitter.taskID
	event.Operation = emitter.operation
	event.Sequence = emitter.sequence
	event.ElapsedSeconds = roundEventSeconds(time.Since(emitter.startedAt))
	event.Timestamp = time.Now().UTC().Format(time.RFC3339Nano)
	encoder := json.NewEncoder(emitter.writer)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(event)
}

func (emitter *agentEventEmitter) taskStarted(summary, nextStage string) {
	emitter.emit(agentProgressEvent{Event: "task.started", Status: "running", Summary: summary, NextStage: nextStage})
}

func (emitter *agentEventEmitter) taskResumed(summary, checkpointID, nextStage string) {
	emitter.emit(agentProgressEvent{Event: "task.resumed", Status: "running", Summary: summary, CheckpointID: checkpointID, NextStage: nextStage})
}

func (emitter *agentEventEmitter) taskCompleted(summary string) {
	emitter.emit(agentProgressEvent{Event: "task.completed", Status: "completed", Summary: summary})
}

func (emitter *agentEventEmitter) taskFailed(summary, stageID, stageName string) {
	emitter.emit(agentProgressEvent{Event: "task.failed", Status: "failed", StageID: stageID, StageName: stageName, Summary: summary})
}

func (emitter *agentEventEmitter) warning(stageID, stageName, summary string, riskCodes []string) {
	emitter.emit(agentProgressEvent{Event: "warning.detected", Status: "warning", StageID: stageID, StageName: stageName, Summary: summary, RiskCodes: riskCodes})
}

func (emitter *agentEventEmitter) retryStarted(stageID, stageName, artifact, summary string, attempt, totalAttempts int) {
	emitter.emit(agentProgressEvent{
		Event: "retry.started", Status: "running", StageID: stageID, StageName: stageName,
		CurrentArtifact: artifact, Summary: summary, CompletedItems: &attempt, TotalItems: &totalAttempts,
	})
}

func (emitter *agentEventEmitter) artifactReady(stageID, stageName, artifact, summary, checkpointID, nextStage string) {
	emitter.emit(agentProgressEvent{Event: "artifact.ready", Status: "ready", StageID: stageID, StageName: stageName, CurrentArtifact: artifact, Summary: summary, CheckpointID: checkpointID, NextStage: nextStage})
}

func (emitter *agentEventEmitter) checkpointSaved(stageID, stageName, checkpointID, summary string) {
	emitter.emit(agentProgressEvent{Event: "checkpoint.saved", Status: "saved", StageID: stageID, StageName: stageName, CheckpointID: checkpointID, Summary: summary})
}

func (emitter *agentEventEmitter) reviewRequired(stageID, stageName, checkpointID, summary string, riskCodes []string) {
	emitter.emit(agentProgressEvent{Event: "review.required", Status: "paused", StageID: stageID, StageName: stageName, CheckpointID: checkpointID, Summary: summary, NeedsUserReview: true, RiskCodes: riskCodes})
}

type agentStage struct {
	emitter         *agentEventEmitter
	stageID         string
	stageName       string
	nextStage       string
	currentArtifact string
	totalItems      int
	completedItems  int
	summary         string
	startedAt       time.Time
	stop            chan struct{}
	done            chan struct{}
	mu              sync.Mutex
	closed          bool
}

func (emitter *agentEventEmitter) startStage(stageID, stageName, currentArtifact, summary, nextStage string, totalItems int) *agentStage {
	stage := &agentStage{
		emitter: emitter, stageID: stageID, stageName: stageName, nextStage: nextStage,
		currentArtifact: currentArtifact, totalItems: totalItems, summary: summary,
		startedAt: time.Now(), stop: make(chan struct{}), done: make(chan struct{}),
	}
	event := agentProgressEvent{Event: "stage.started", Status: "running", StageID: stageID, StageName: stageName, CurrentArtifact: currentArtifact, Summary: summary, NextStage: nextStage}
	if totalItems > 0 {
		completed := 0
		event.CompletedItems = &completed
		event.TotalItems = &totalItems
	}
	emitter.emit(event)
	if emitter != nil && emitter.enabled {
		go stage.heartbeatLoop(agentHeartbeatInterval())
	} else {
		close(stage.done)
	}
	return stage
}

func agentHeartbeatInterval() time.Duration {
	value := strings.TrimSpace(os.Getenv("OFFICE_AGENT_HEARTBEAT_SECONDS"))
	seconds, err := strconv.Atoi(value)
	if err != nil || seconds < 15 || seconds > 30 {
		return defaultHeartbeatInterval
	}
	return time.Duration(seconds) * time.Second
}

func (stage *agentStage) heartbeatLoop(interval time.Duration) {
	defer close(stage.done)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			stage.mu.Lock()
			if stage.closed {
				stage.mu.Unlock()
				return
			}
			completed, total := stage.completedItems, stage.totalItems
			artifact, summary := stage.currentArtifact, stage.summary
			stage.mu.Unlock()
			event := agentProgressEvent{Event: "stage.progress", Status: "running", StageID: stage.stageID, StageName: stage.stageName, CurrentArtifact: artifact, Summary: summary, NextStage: stage.nextStage}
			if total > 0 {
				event.CompletedItems = &completed
				event.TotalItems = &total
			}
			stage.emitter.emit(event)
		case <-stage.stop:
			return
		}
	}
}

func (stage *agentStage) progress(completed int, artifact, summary string) {
	if stage == nil {
		return
	}
	stage.mu.Lock()
	stage.completedItems = completed
	if artifact != "" {
		stage.currentArtifact = artifact
	}
	if summary != "" {
		stage.summary = summary
	}
	total, currentArtifact, currentSummary := stage.totalItems, stage.currentArtifact, stage.summary
	stage.mu.Unlock()
	event := agentProgressEvent{Event: "stage.progress", Status: "running", StageID: stage.stageID, StageName: stage.stageName, CurrentArtifact: currentArtifact, Summary: currentSummary, NextStage: stage.nextStage}
	if total > 0 {
		event.CompletedItems = &completed
		event.TotalItems = &total
	}
	stage.emitter.emit(event)
}

func (stage *agentStage) complete(summary, checkpointID string) {
	if stage == nil {
		return
	}
	stage.close()
	stage.mu.Lock()
	completed, total := stage.completedItems, stage.totalItems
	artifact := stage.currentArtifact
	if total > 0 && completed < total {
		completed = total
	}
	stage.mu.Unlock()
	event := agentProgressEvent{Event: "stage.completed", Status: "completed", StageID: stage.stageID, StageName: stage.stageName, CurrentArtifact: artifact, Summary: summary, CheckpointID: checkpointID, NextStage: stage.nextStage}
	if total > 0 {
		event.CompletedItems = &completed
		event.TotalItems = &total
	}
	stage.emitter.emit(event)
}

func (stage *agentStage) fail(summary string) {
	if stage == nil {
		return
	}
	stage.close()
	stage.emitter.emit(agentProgressEvent{Event: "stage.completed", Status: "failed", StageID: stage.stageID, StageName: stage.stageName, CurrentArtifact: stage.currentArtifact, Summary: summary, NextStage: stage.nextStage})
}

func (stage *agentStage) close() {
	stage.mu.Lock()
	if stage.closed {
		stage.mu.Unlock()
		return
	}
	stage.closed = true
	close(stage.stop)
	stage.mu.Unlock()
	<-stage.done
}

func roundEventSeconds(value time.Duration) float64 {
	seconds, _ := strconv.ParseFloat(fmt.Sprintf("%.3f", value.Seconds()), 64)
	return seconds
}
