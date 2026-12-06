package tools

import (
	"context"
	"fmt"

	"github.com/quebragalho-dev/quebragalho-cli/internal/modelregistry"
)

const escalateToModelMetaKey = "escalate_to_model"

type escalateModelTool struct {
	baseTool
	registry modelregistry.Registry
}

func NewEscalateModelTool() Tool {
	registry, err := modelregistry.DefaultRegistry()
	if err != nil {
		registry = modelregistry.Registry{}
	}
	return newEscalateModelTool(registry)
}

func newEscalateModelTool(registry modelregistry.Registry) escalateModelTool {
	return escalateModelTool{
		baseTool: baseTool{
			name:        "escalate_model",
			description: "Escalate the current model to its stronger upgrade target for the rest of this run. Use when the task is harder than expected. No effect if already on the strongest available model.",
			parameters: Schema{
				Type: "object",
				Properties: map[string]PropertySchema{
					"reason": {
						Type:        "string",
						Description: "Optional short note on why a stronger model is needed (recorded for transcript context only).",
					},
				},
				Required:             []string{},
				AdditionalProperties: false,
			},
			safety: Safety{
				SideEffect:      SideEffectNone,
				Permission:      PermissionAllow,
				Reason:          "Requests a mid-run switch to a stronger model; the agent loop performs the switch.",
				AdvertiseInAuto: true,
			},
			capabilities: ToolCapabilities{Effect: EffectInteractive, ThreadSafe: false},
		},
		registry: registry,
	}
}

func (tool escalateModelTool) Run(ctx context.Context, args map[string]any) Result {
	return tool.RunWithOptions(ctx, args, RunOptions{})
}

func (tool escalateModelTool) RunWithOptions(_ context.Context, args map[string]any, options RunOptions) Result {
	if _, err := stringArgWithEmpty(args, "reason", "", false, true); err != nil {
		return errorResult("Error: Invalid arguments for escalate_model: " + err.Error())
	}

	current := options.Model
	target, ok := tool.registry.UpgradeTarget(current)
	if !ok {
		label := current
		if label == "" {
			label = "current model"
		}
		return okResult(fmt.Sprintf("Already using the strongest available model (%s); no escalation performed.", label))
	}

	return Result{
		Status: StatusOK,
		Output: fmt.Sprintf("Escalating from %s to %s for the rest of this run.", current, target.ID),
		Meta:   map[string]string{escalateToModelMetaKey: target.ID},
	}
}
