package store

import "testing"

func TestStateExits(t *testing.T) {
	checkExits(t, threadExits, []ThreadState{ThreadCreating, ThreadActive, ThreadParked, ThreadHold}, []ThreadState{ThreadClosed})
	checkExits(t, bindingExits, []BindingState{BindingActive}, []BindingState{BindingClosed})
	checkExits(t, inboundExits, []InboundState{InboundQueued, InboundHeld}, []InboundState{InboundDone, InboundIgnored})
	checkExits(t, inputExits, []InputState{InputRequested, InputHanded, InputUnknown}, []InputState{InputDelivered, InputHandled, InputCancelled, InputFailed})
	checkExits(t, runExits, []RunState{RunStarting, RunRunning}, []RunState{RunCompleted, RunFailed, RunInterrupted, RunCancelled})
	checkExits(t, outExits, []OutState{OutQueued, OutSending, OutUnknown}, []OutState{OutSent, OutDropped})
	checkExits(t, questionExits, []QuestionState{QuestionPending}, []QuestionState{QuestionAnswered, QuestionSkipped, QuestionExpired, QuestionCancelled, QuestionDisconnected})
	checkExits(t, notificationExits, []NotificationState{NotificationQueued, NotificationSending, NotificationUnknown}, []NotificationState{NotificationSent, NotificationDropped})
	checkExits(t, taskExits, []TaskState{TaskQueued, TaskRunning}, []TaskState{TaskDone, TaskFailed, TaskCancelled})
	checkExits(t, mirrorExits, []MirrorState{MirrorTracking, MirrorBaseline, MirrorMissing, MirrorIgnored}, nil)
	checkExits(t, goalExits, []GoalState{GoalUnset, GoalActive, GoalPaused, GoalCompleted, GoalCancelled}, nil)
}

func checkExits[S ~string](t *testing.T, exits func(S) []S, live, terminal []S) {
	t.Helper()
	reachable := make(map[S]bool, len(live)+len(terminal))
	for _, s := range terminal {
		reachable[s] = true
		if len(exits(s)) != 0 {
			t.Errorf("terminal state %s has mutable history", s)
		}
	}
	for _, s := range live {
		for _, next := range exits(s) {
			if next == s {
				t.Errorf("state %s has a self-transition", s)
			}
			if len(terminal) == 0 {
				reachable[s] = true
			}
		}
	}
	for range live {
		for _, s := range live {
			for _, next := range exits(s) {
				reachable[s] = reachable[s] || reachable[next]
			}
		}
	}
	for _, s := range live {
		if !reachable[s] {
			t.Errorf("state %s has no exit", s)
		}
	}
	if len(exits(S("invalid"))) != 0 {
		t.Error("invalid state has an exit")
	}
}
