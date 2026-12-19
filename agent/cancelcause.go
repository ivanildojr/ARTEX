package agent

import (
	"context"
	"errors"
	"fmt"
)

// AbortCause names why an agent run's context was cancelled. Every cancellation
// site should attach one so the activity trace can report the real initiator.
type AbortCause struct {
	Code  string
	Short string
	Text  string
}

func (c *AbortCause) Error() string { return c.Text }

func cause(code, short, text string) *AbortCause {
	return &AbortCause{Code: code, Short: short, Text: text}
}

// Causef builds a cause that includes runtime-specific detail.
func Causef(code, short, format string, args ...any) *AbortCause {
	return &AbortCause{Code: code, Short: short, Text: fmt.Sprintf(format, args...)}
}

var (
	// Task-level execution context.
	AbortPausedByUser = cause("paused_by_user", "The user paused the task",
		"The user paused the task through the task control endpoint (POST /api/tasks/{id}/control, action=pause). This Planner/Worker run was cancelled on purpose; running intents go back to the frontier (open) and are claimed again and executed from the start after the task is resumed")
	AbortPausedByOrchestrator = cause("paused_by_orchestrator", "The orchestration agent paused the task",
		"The orchestration agent called the pause_task tool to pause this task. This Planner/Worker run was cancelled on purpose; running intents go back to the frontier (open) and are executed again after resuming")
	AbortTaskDeleted = cause("task_deleted", "The task was deleted",
		"The task is being deleted (DELETE /api/tasks/{id}); the deletion barrier cancelled the Planner, Workers and main Agent running for this task; the result of this run will no longer be used")
	AbortPausedOnReload = cause("paused_on_reload", "Backend restored the paused task state",
		"At startup the backend restored the task pause from the state persisted in the database. This run was cancelled; normally there is no running Agent during the restore phase")
	AbortGoalMet = cause("goal_met", "The planner judged the task goals met",
		"The planner judged the task goals met and set the task to done, then cancelled the Workers still running; those intents are marked stopped, not failed")
	AbortSettleDrainTimeout = cause("settle_drain_timeout", "Task-timeout wrap-up wait ran out",
		"After the task reached its timeout it waited for the running Workers to wrap up gracefully, but the 90-second drain grace was still not enough, so a hard cancel was performed; intents are marked exhausted, and the facts and assets already written during wrap-up are kept")

	// Per-work context.
	AbortKilledByPlanner = cause("killed_by_planner", "The planner terminated this intent",
		"The planner terminated this intent on purpose by calling kill_work, usually meaning the direction drifted off course or is no longer worth continuing; the intent is marked stopped and is not claimed again automatically")
	AbortWorkPausedByUser = cause("work_paused_by_user", "The user paused this Worker intent",
		"The user paused the running Worker. This call was cancelled and the intent became paused; the intents, facts, vulnerabilities and activity records already registered are all kept, and it is executed again from the start after resuming")
	AbortWorkCancelledByUser = cause("work_cancelled_by_user", "The user deleted this Worker intent",
		"The user deleted the running Worker. This call was cancelled; after the Worker leaves the write zone, the server handles the intent according to the deletion mode the user chose — a soft delete only marks it as deleted and keeps all output, while a hard delete cascades to remove the intent and the downstream nodes supported only by it")
	AbortWorkFinished = cause("work_finished", "Worker finished normally, context freed",
		"The Worker finished normally and the engine released its context resources in detachWork. This is not a run interruption; if it appears in an interruption message, the cancellation and the wrap-up events raced")
	AbortPausedRaceGuard = cause("paused_race_guard", "New run refused while task is paused",
		"While the task is paused, the engine refuses to issue new execution contexts, to prevent a race between claim and pause from letting a Worker keep starting; claimed intents go back to the frontier")

	// Main Agent and standalone conversation contexts.
	AbortChatStoppedByUser = cause("chat_stopped_by_user", "The user stopped this chat turn",
		"The user clicked stop and actively aborted this turn of the main Agent or conversation Agent. The activity records already produced are kept, and the next message can still be sent")
	AbortChatPausedWithTask = cause("chat_paused_with_task", "Task paused; main Agent chat aborted",
		"When the user paused the task, the main Agent chat that was running was cancelled along with it. The activity records already produced are kept; after the task is resumed this turn's message is not replayed automatically")
	AbortChatTurnFinished = cause("chat_turn_finished", "Chat turn finished; context freed",
		"This chat turn finished normally and the server is releasing the context resources of that turn. This is not a run interruption; if it appears in an interruption message, the cancellation and the wrap-up events raced")

	// Process-level and per-run hard backstop.
	AbortShutdown = cause("shutdown", "The backend process is shutting down",
		"The backend process received SIGINT or SIGTERM and is restarting, updating or shutting down. All running Agents are cancelled; running intents left over after a restart are reset to open and executed again")
	AbortRunHardTimeout = cause("run_hard_timeout", "Single-run hard timeout backstop fired",
		"A single run exceeded the soft wall-clock budget plus the extra grace, meaning a model request or some tool did not return for a long time, so the normal turn-boundary wrap-up could not run. Focus on the last tool call that had not returned before the interruption")
)

// AbortReason resolves the named cause attached to a cancelled run context.
func AbortReason(ctx context.Context) (code, short, text string, ok bool) {
	c := context.Cause(ctx)
	if c == nil {
		return "", "", "", false
	}
	var ac *AbortCause
	if errors.As(c, &ac) {
		return ac.Code, ac.Short, ac.Text, true
	}
	switch {
	case errors.Is(c, context.DeadlineExceeded):
		return "deadline_exceeded", "The upstream context reached its deadline",
			"The upstream context reached its deadline, but whoever set it did not attach a named cause via WithTimeoutCause: " + c.Error(), true
	case errors.Is(c, context.Canceled):
		return "canceled_no_cause", "The canceller did not attach a named cause",
			"The upstream context was cancelled, but the canceller did not attach a named cause via context.WithCancelCause; register a cause in agent/cancelcause.go and wire it into that cancellation point", true
	default:
		return "other", firstLine(c.Error(), 80), c.Error(), true
	}
}
