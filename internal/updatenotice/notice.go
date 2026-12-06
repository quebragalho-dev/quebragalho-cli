package updatenotice

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/envbool"
	"github.com/quebragalho-dev/quebragalho-cli/internal/update"
)

type Config struct {
	CurrentVersion string
	InstallMethod  update.InstallMethod
	Env            func(string) string
	Now            func() time.Time
	GitHubEndpoint string
	NpmEndpoint    string
}

const CheckInterval = 10 * time.Minute

func ChangelogURL(version string) string {
	return "https://github.com/" + update.DefaultRepository + "/blob/v" + strings.TrimSpace(version) + "/CHANGELOG.md"
}

func Enabled(config Config) bool {
	if strings.TrimSpace(config.CurrentVersion) == "dev" {
		return false
	}
	if config.InstallMethod == update.InstallMethodHomebrew {
		return false
	}
	if envbool.Parse(lookupEnv(config.Env, "QG_NO_UPDATE_CHECK"), false) {
		return false
	}
	return true
}

func Due(config Config, state State) bool {
	elapsed := now(config.Now).Sub(state.LastCheck)
	if elapsed < 0 {
		return true
	}
	return elapsed >= CheckInterval
}

func Update(path string, mutate func(*State)) error {
	state := Load(path)
	mutate(&state)
	return Save(path, state)
}

func RecordCheck(path string, refreshed State) error {
	return Update(path, func(current *State) {
		current.LastCheck = refreshed.LastCheck
		if refreshed.LatestVersion != "" {
			current.LatestVersion = refreshed.LatestVersion
		}
	})
}

func Refresh(ctx context.Context, config Config, state State) State {
	if latest, ok := checkLatest(ctx, config); ok {
		state.LatestVersion = latest
	}
	state.LastCheck = now(config.Now)
	return state
}

func PromptVersion(config Config, state State) string {
	latest := strings.TrimSpace(state.LatestVersion)
	if latest == "" || latest == strings.TrimSpace(state.SkippedVersion) {
		return ""
	}
	newer, err := update.CompareVersions(latest, config.CurrentVersion)
	if err != nil || newer <= 0 {
		return ""
	}
	return latest
}

func checkLatest(ctx context.Context, config Config) (string, bool) {
	if config.InstallMethod == update.InstallMethodNpm {
		result, err := update.CheckNpm(ctx, update.Options{
			CurrentVersion: config.CurrentVersion,
			Endpoint:       strings.TrimSpace(config.NpmEndpoint),
		})
		if err != nil {
			return "", false
		}
		return result.LatestVersion, true
	}
	result, err := update.Check(ctx, update.Options{
		CurrentVersion: config.CurrentVersion,
		Endpoint:       strings.TrimSpace(config.GitHubEndpoint),
	})
	if err != nil {
		return "", false
	}
	return result.LatestVersion, true
}

func now(clock func() time.Time) time.Time {
	if clock == nil {
		return time.Now()
	}
	return clock()
}

func lookupEnv(env func(string) string, key string) string {
	if env == nil {
		return os.Getenv(key)
	}
	return env(key)
}
