package evaluator

import (
	"context"
	"fmt"
)

type llmJudgeEvaluator struct {
	judge Judge
}

func newLLMJudgeEvaluator(judge Judge) *llmJudgeEvaluator {
	return &llmJudgeEvaluator{judge: judge}
}

func (*llmJudgeEvaluator) Name() string { return string(KindLLMJudge) }

func (e *llmJudgeEvaluator) Evaluate(ctx context.Context, req Request) (Result, error) {
	if req.Rule.Prompt == "" {
		return Result{}, fmt.Errorf("%w: LLM judge rule %q has no prompt", ErrInvalidRule, req.Rule.ID)
	}
	verdict, err := e.judge.Judge(ctx, JudgeRequest{
		Prompt:   req.Rule.Prompt,
		Criteria: req.Rule.Criteria,
		Output:   selectTarget(req),
	})
	if err != nil {
		return Result{}, fmt.Errorf("llm judge evaluator: %w", err)
	}
	message := verdict.Reason
	if message == "" {
		if verdict.Passed {
			message = "judge accepted the output"
		} else {
			message = "judge rejected the output"
		}
	}
	return Result{Passed: verdict.Passed, Evaluator: string(KindLLMJudge), Message: message}, nil
}
