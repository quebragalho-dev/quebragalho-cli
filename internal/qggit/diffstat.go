package qggit

import (
	"strconv"
	"strings"
)

type DiffStat struct {
	FilesChanged int
	Insertions   int
	Deletions    int
}

func (stat DiffStat) NetLOC() int {
	return stat.Insertions - stat.Deletions
}

func ParseDiffStat(stat string) DiffStat {
	summary := ""
	for _, line := range strings.Split(stat, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.Contains(trimmed, "changed,") || strings.Contains(trimmed, "changed ") {
			if strings.Contains(trimmed, "file") {
				summary = trimmed
			}
		}
	}
	if summary == "" {
		return DiffStat{}
	}
	result := DiffStat{}
	for _, segment := range strings.Split(summary, ",") {
		segment = strings.TrimSpace(segment)
		fields := strings.Fields(segment)
		if len(fields) < 2 {
			continue
		}
		count, err := strconv.Atoi(fields[0])
		if err != nil {
			continue
		}
		switch {
		case strings.HasPrefix(fields[1], "file"):
			result.FilesChanged = count
		case strings.HasPrefix(fields[1], "insertion"):
			result.Insertions = count
		case strings.HasPrefix(fields[1], "deletion"):
			result.Deletions = count
		}
	}
	return result
}
