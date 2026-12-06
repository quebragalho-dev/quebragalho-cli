package agent

type CompletionDecision string

const (
	CompletionUncertain  CompletionDecision = "uncertain"
	CompletionComplete   CompletionDecision = "complete"
	CompletionIncomplete CompletionDecision = "incomplete"
)

type completionAction string

const (
	completionActionNone          completionAction = ""
	completionActionContinue      completionAction = "continue"
	completionActionSemanticCheck completionAction = "semantic_check"
)

type completionEvaluation struct {
	Decision CompletionDecision
	Action   completionAction
	Reason   string
}

type completionPolicy struct {
	continueNudges         int
	requireSemanticCheck   bool
	semanticCheckRequested bool
}

func newCompletionPolicy(requireSemanticCheck bool) *completionPolicy {
	return &completionPolicy{requireSemanticCheck: requireSemanticCheck}
}

func (policy *completionPolicy) evaluate(text string, context completionContext) completionEvaluation {
	if reason := selfReportedIncompletion(text); reason != "" {
		return completionEvaluation{Decision: CompletionIncomplete, Reason: reason}
	}

	cue := endsWithContinuationCue(text)
	if cue || context.PlanPending {
		if policy.continueNudges < maxContinueNudges {
			policy.continueNudges++
			reason := "your message ended mid-step"
			if !cue {
				reason = "pending plan items remain — finish them, or mark them complete with update_plan if you are done"
			}
			return completionEvaluation{
				Decision: CompletionUncertain,
				Action:   completionActionContinue,
				Reason:   reason,
			}
		}
		if cue {
			return completionEvaluation{
				Decision: CompletionIncomplete,
				Reason:   "your message ended mid-step",
			}
		}
	}

	if policy.requireSemanticCheck && !policy.semanticCheckRequested {
		policy.semanticCheckRequested = true
		return completionEvaluation{
			Decision: CompletionUncertain,
			Action:   completionActionSemanticCheck,
		}
	}

	return completionEvaluation{Decision: CompletionComplete, Action: completionActionNone}
}
