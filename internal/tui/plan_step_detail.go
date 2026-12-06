package tui

import (
	"fmt"
	"strings"
	"time"
)

type planStepWork struct {
	tool    string
	summary string
	detail  string
}

func isPlanWorkTool(name string) bool {
	switch name {
	case "write_file", "edit_file", "apply_patch", "bash", "exec_command":
		return true
	}
	return false
}

func isPlanCommandTool(name string) bool {
	return name == "bash" || name == "exec_command"
}

func planStepWorkSummary(row transcriptRow) string {
	text := strings.TrimSpace(strings.SplitN(row.text, "\n", 2)[0])
	if text == "" {
		text = row.tool
	}
	return text
}

func (m model) captureStepWork(row transcriptRow) model {
	if row.kind != rowToolResult || !isPlanWorkTool(row.tool) {
		return m
	}
	key := currentStepContent(m.plan.steps)
	if key == "" {
		return m
	}
	if m.stepWork == nil {
		m.stepWork = map[string][]planStepWork{}
	}
	m.stepWork[key] = append(m.stepWork[key], planStepWork{tool: row.tool, summary: planStepWorkSummary(row), detail: row.detail})
	return m
}

func (m model) captureStepNarration(text string) model {
	text = strings.TrimSpace(text)
	if text == "" {
		return m
	}
	key := currentStepContent(m.plan.steps)
	if key == "" {
		return m
	}
	if m.stepNarration == nil {
		m.stepNarration = map[string][]string{}
	}
	prev := m.stepNarration[key]
	if n := len(prev); n > 0 && prev[n-1] == text {
		return m
	}
	m.stepNarration[key] = append(prev, text)
	return m
}

const planStepDetailRowID = "plan/step-detail"

func dropTranscriptRowsByID(rows []transcriptRow, id string) []transcriptRow {
	if id == "" {
		return rows
	}
	out := make([]transcriptRow, 0, len(rows))
	for _, r := range rows {
		if r.id != id {
			out = append(out, r)
		}
	}
	return out
}

func (m model) appendPlanStepCard(stepIndex int, explanation string, loading bool) []transcriptRow {
	step := m.plan.steps[stepIndex]
	work := m.stepWork[step.content]

	var changes, commands []planStepWork
	for _, w := range work {
		if isPlanCommandTool(w.tool) {
			commands = append(commands, w)
		} else {
			changes = append(changes, w)
		}
	}
	done := step.status == "completed" || step.status == "failed"

	sections := []commandSection{{
		Title: step.content,
		Lines: m.planStepOutcomeLines(step, len(changes), len(commands)),
	}}

	sections = append(sections, commandSection{
		Title: planStepExplanationTitle(step.status),
		Lines: m.planStepExplanationLines(step, explanation, loading),
	})

	if note := strings.TrimSpace(step.notes); note != "" {
		label := "Plano"
		if done {
			label = "Notas"
		}
		sections = append(sections, commandSection{Title: label, Lines: planWrapText(note, 76)})
	}

	if len(changes) > 0 {
		sections = append(sections, commandSection{
			Title: fmt.Sprintf("Arquivos alterados (%d)", len(changes)),
			Lines: planChangeLines(changes),
		})
	}
	if len(commands) > 0 {
		sections = append(sections, commandSection{
			Title: fmt.Sprintf("Comandos executados (%d)", len(commands)),
			Lines: planCommandLines(commands),
		})
	}

	card := renderPlanCard(commandOutput{
		Title:    fmt.Sprintf("Passo %d de %d do plano · %s", stepIndex+1, len(m.plan.steps), planStepStateLabel(step.status)),
		Status:   planStepDetailStatus(step.status),
		Sections: sections,
		Hints:    []string{planStepDetailHint(step.status)},
	})
	return appendTranscriptRow(m.transcript, transcriptRow{kind: rowSystem, tool: "plan", id: planStepDetailRowID, text: card})
}

func planStepExplanationKey(step planStep) string {
	return step.status + "\x00" + step.content
}

func (m model) planStepOutcomeLines(step planStep, nChanges, nCommands int) []string {
	switch step.status {
	case "completed":
		head := "Concluído."
		if d := formatPlanStepDuration(step.completedAt.Sub(step.startedAt)); d != "" {
			head = "Concluído em " + d + "."
		}
		return []string{head, planWorkTally("Concluído", nChanges, nCommands)}
	case "failed":
		head := "Falhou."
		if d := formatPlanStepDuration(step.completedAt.Sub(step.startedAt)); d != "" {
			head = "Falhou após " + d + "."
		}
		return []string{head, planWorkTally("Tentado", nChanges, nCommands)}
	case "in_progress":
		head := "Em andamento."
		if d := formatPlanStepDuration(m.planNow().Sub(step.startedAt)); d != "" {
			head = "Em andamento há " + d + "."
		}
		return []string{head, planWorkTally("Até agora", nChanges, nCommands)}
	default:
		return []string{"Ainda não começou; veja o que fará."}
	}
}

func planStepExplanationTitle(status string) string {
	switch status {
	case "completed", "failed":
		return "O que foi feito"
	case "in_progress":
		return "O que está sendo feito"
	default:
		return "O que será feito"
	}
}

func (m model) planStepExplanationLines(step planStep, explanation string, loading bool) []string {
	if loading {
		return []string{"Escrevendo explicação…"}
	}
	if e := strings.TrimSpace(explanation); e != "" {
		return planWrapText(e, 76)
	}
	switch step.status {
	case "completed":
		return planWrapText("Este passo terminou. Os arquivos e comandos tocados estão listados abaixo.", 76)
	case "failed":
		return planWrapText("Este passo falhou. O que ele tentou está listado abaixo.", 76)
	case "in_progress":
		return planWrapText("Trabalho em andamento. Alterações e comandos aparecem abaixo conforme acontecem.", 76)
	default:
		return planWrapText("Quando o agente chegar nele, alterações e comandos aparecem aqui.", 76)
	}
}

func planWorkTally(verb string, nChanges, nCommands int) string {
	if nChanges == 0 && nCommands == 0 {
		return "Sem alterações ou comandos ainda."
	}
	var parts []string
	if nChanges > 0 {
		parts = append(parts, pluralNoun(nChanges, "arquivo alterado", "arquivos alterados"))
	}
	if nCommands > 0 {
		parts = append(parts, pluralNoun(nCommands, "comando", "comandos"))
	}
	return verb + ": " + strings.Join(parts, ", ") + "."
}

func planChangeLines(items []planStepWork) []string {
	var out []string
	for _, w := range items {
		head := "• " + w.summary
		if add, del := planDiffStat(w.detail); add+del > 0 {
			head += fmt.Sprintf("  (+%d −%d)", add, del)
		}
		out = append(out, head)
		out = append(out, planDetailExcerpt(w.detail, 3)...)
	}
	return out
}

func planCommandLines(items []planStepWork) []string {
	var out []string
	for _, w := range items {
		out = append(out, "• "+w.summary)
		out = append(out, planDetailExcerpt(w.detail, 3)...)
	}
	return out
}

func planDiffStat(detail string) (added, removed int) {
	for _, line := range strings.Split(detail, "\n") {
		switch {
		case strings.HasPrefix(line, "+++") || strings.HasPrefix(line, "---"):
			continue
		case strings.HasPrefix(line, "+"):
			added++
		case strings.HasPrefix(line, "-"):
			removed++
		}
	}
	return added, removed
}

func planDetailExcerpt(detail string, max int) []string {
	if strings.TrimSpace(detail) == "" {
		return nil
	}
	var kept []string
	for _, line := range strings.Split(detail, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		kept = append(kept, strings.TrimSpace(line))
	}
	more := 0
	if len(kept) > max {
		more = len(kept) - max
		kept = kept[:max]
	}
	if more > 0 {
		kept = append(kept, fmt.Sprintf("… (%d more line%s)", more, map[bool]string{true: "s", false: ""}[more != 1]))
	}
	return kept
}

func planStepStateLabel(status string) string {
	switch status {
	case "completed":
		return "concluído"
	case "failed":
		return "falhou"
	case "in_progress":
		return "em andamento"
	default:
		return "a seguir"
	}
}

func planStepDetailStatus(status string) commandStatus {
	switch status {
	case "completed":
		return commandStatusOK
	case "failed":
		return commandStatusBlocked
	default:
		return commandStatusInfo
	}
}

func planStepDetailHint(status string) string {
	switch status {
	case "completed", "failed":
		return "o que foi feito neste passo"
	case "in_progress":
		return "o que este passo está fazendo agora"
	default:
		return "o que este passo fará"
	}
}

func formatPlanStepDuration(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()+0.5))
	}
	mins := int(d / time.Minute)
	secs := int((d % time.Minute) / time.Second)
	if secs == 0 {
		return fmt.Sprintf("%dm", mins)
	}
	return fmt.Sprintf("%dm %ds", mins, secs)
}

func planWrapText(s string, width int) []string {
	if width < 8 {
		width = 8
	}
	var out []string
	for _, para := range strings.Split(strings.TrimSpace(s), "\n") {
		words := strings.Fields(para)
		if len(words) == 0 {
			continue
		}
		line := words[0]
		for _, w := range words[1:] {
			if len(line)+1+len(w) > width {
				out = append(out, line)
				line = w
				continue
			}
			line += " " + w
		}
		out = append(out, line)
	}
	return out
}
