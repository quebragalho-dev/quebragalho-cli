package swarm

import (
	"context"
	"errors"

	"github.com/quebragalho-dev/quebragalho-cli/internal/specialist"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

func NewSpecialistLauncher(executor specialist.Executor) MemberLauncher {
	return FuncLauncher{Run: func(ctx context.Context, spec MemberSpec) (MemberResult, error) {
		permissionMode := spec.PermissionMode
		if permissionMode == "" {
			permissionMode = permissionModeAuto
		}
		manifest := specialistManifestForMember(spec)
		res, err := executor.Run(ctx, specialist.TaskParameters{
			Name:        spec.AgentType,
			Prompt:      spec.Task,
			Description: spec.AgentType + " · team " + spec.Team,
			Manifest:    &manifest,
		}, specialist.TaskRunOptions{
			ParentModel:    spec.Model,
			Cwd:            spec.Cwd,
			PermissionMode: permissionMode,
			MemberAutonomy: true,
		})
		if err != nil {
			return MemberResult{SessionID: res.SessionID}, err
		}
		if res.Result.Status == tools.StatusError {
			return MemberResult{SessionID: res.SessionID}, errors.New(res.Result.Output)
		}
		return MemberResult{Result: res.Result.Output, SessionID: res.SessionID}, nil
	}}
}

var swarmMemberToolGroups = []string{"read-only", "edit", "execute", "plan"}

func specialistManifestForMember(spec MemberSpec) specialist.Manifest {
	return specialist.Manifest{
		Metadata: specialist.Metadata{
			Name:        spec.AgentType,
			Description: "Swarm " + spec.AgentType + " member.",
			Tools:       swarmMemberToolGroups,
		},
		SystemPrompt: spec.SystemPrompt,
		Location:     specialist.LocationBuiltin,
		FilePath:     "(swarm)",
	}
}
