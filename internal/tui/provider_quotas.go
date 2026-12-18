package tui

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/quebragalho-dev/quebragalho-cli/internal/config"
	"github.com/quebragalho-dev/quebragalho-cli/internal/i18n"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providercatalog"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providerquota"
	"github.com/quebragalho-dev/quebragalho-cli/internal/providers/acpagent"
)

type providerQuotaEntry struct {
	CatalogID string
	Name      string
	Loading   bool
	Snapshot  *providerquota.Snapshot
	Err       string
	NoInfo    bool
}

type providerQuotasResult struct {
	picker  *commandPicker
	entries []providerQuotaEntry
}

type providerQuotaEntryResult struct {
	picker *commandPicker
	entry  providerQuotaEntry
}

type officialClientRef struct {
	Descriptor providercatalog.Descriptor
	Profile    config.ProviderProfile
}

func (m model) connectedOfficialRefs() []officialClientRef {
	seen := map[string]bool{}
	refs := []officialClientRef{}
	add := func(profile config.ProviderProfile) {
		descriptor, ok := m.descriptorForProfile(profile)
		if !ok || descriptor.Agent == nil {
			return
		}
		id := strings.TrimSpace(descriptor.ID)
		if id == "" || seen[strings.ToLower(id)] {
			return
		}
		seen[strings.ToLower(id)] = true
		refs = append(refs, officialClientRef{Descriptor: descriptor, Profile: profile})
	}
	if config.HasProviderProfile(m.providerProfile) && !m.activeProviderDisconnected {
		add(m.providerProfile)
	}
	for _, profile := range m.savedProviders {
		add(profile)
	}
	order := map[string]int{}
	for i, id := range providercatalog.OfficialOrder() {
		order[providercatalog.NormalizeID(id)] = i
	}
	for i := range refs {
		if _, ok := order[providercatalog.NormalizeID(refs[i].Descriptor.ID)]; !ok {
			order[providercatalog.NormalizeID(refs[i].Descriptor.ID)] = 1000 + i
		}
	}
	for i := 1; i < len(refs); i++ {
		for j := i; j > 0; j-- {
			ai := order[providercatalog.NormalizeID(refs[j-1].Descriptor.ID)]
			bi := order[providercatalog.NormalizeID(refs[j].Descriptor.ID)]
			if bi < ai {
				refs[j-1], refs[j] = refs[j], refs[j-1]
			} else {
				break
			}
		}
	}
	return refs
}

func (m model) fetchProviderQuotasCmd() tea.Cmd {
	p := m.picker
	refs := m.connectedOfficialRefs()
	parent := m.ctx
	if parent == nil {
		parent = context.Background()
	}
	if len(refs) == 0 {
		return func() tea.Msg { return providerQuotasResult{picker: p} }
	}
	cmds := make([]tea.Cmd, 0, len(refs))
	for _, ref := range refs {
		ref := ref
		cmds = append(cmds, func() tea.Msg {
			return providerQuotaEntryResult{picker: p, entry: fetchProviderQuotaEntry(parent, ref)}
		})
	}
	return tea.Batch(cmds...)
}

func fetchProviderQuotaEntry(parent context.Context, ref officialClientRef) (entry providerQuotaEntry) {
	entry = providerQuotaEntry{CatalogID: ref.Descriptor.ID, Name: ref.Descriptor.Name}
	agent := ref.Descriptor.Agent
	if agent != nil && len(agent.UsageArgs) > 0 && strings.TrimSpace(agent.UsageFormat) != "" {
		spec, err := acpagent.SpecFor(ref.Descriptor, ref.Profile.AgentAuthMethod)
		if err != nil {
			entry.NoInfo = true
			return entry
		}
		ctx, cancel := context.WithTimeout(parent, 8*time.Second)
		defer cancel()
		snap, err := acpagent.QuotaFromCommand(ctx, acpagent.Options{Spec: spec, Account: ref.Profile.Account}, append([]string{}, agent.UsageArgs...), strings.TrimSpace(agent.UsageFormat))
		if err != nil {
			entry.NoInfo = true
		} else {
			c := snap
			entry.Snapshot = &c
		}
		return entry
	}
	spec, err := acpagent.SpecFor(ref.Descriptor, ref.Profile.AgentAuthMethod)
	if err != nil {
		entry.NoInfo = true
		return entry
	}
	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	defer cancel()
	snap, err := acpagent.QuotaFromACP(ctx, acpagent.Options{Spec: spec, Model: strings.TrimSpace(ref.Profile.Model), Account: ref.Profile.Account})
	if err != nil {
		if errors.Is(err, acpagent.ErrQuotaUnsupported) {
			entry.NoInfo = true
		} else {
			var loginErr *acpagent.LoginRequiredError
			if errors.As(err, &loginErr) {
				entry.NoInfo = true
			} else {
				msg := stripControls(strings.TrimSpace(err.Error()), false)
				if strings.Contains(msg, "-32601") {
					entry.NoInfo = true
				} else {
					entry.Err = truncateRunes(msg, 140)
				}
			}
		}
		return entry
	}
	c := snap
	entry.Snapshot = &c
	return entry
}

func quotaWindowLabel(window string) string {
	w := strings.ToUpper(strings.TrimSpace(window))
	switch w {
	case "PT5H":
		return i18n.T("tui.final.quota.hours5")
	case "P1D":
		return i18n.T("tui.final.quota.daily")
	case "P7D":
		return i18n.T("tui.final.quota.weekly")
	case "P30D", "P1M":
		return i18n.T("tui.final.quota.monthly")
	}
	if strings.HasPrefix(w, "PT") && strings.HasSuffix(w, "H") {
		num := strings.TrimSuffix(strings.TrimPrefix(w, "PT"), "H")
		if n, err := strconv.Atoi(strings.TrimSpace(num)); err == nil && n > 0 {
			return i18n.T("tui.final.quota.hoursN", n)
		}
	}
	if strings.HasPrefix(w, "PT") && strings.HasSuffix(w, "M") {
		num := strings.TrimSuffix(strings.TrimPrefix(w, "PT"), "M")
		if n, err := strconv.Atoi(strings.TrimSpace(num)); err == nil && n > 0 {
			return i18n.T("tui.final.quota.minutesN", n)
		}
	}
	if strings.HasPrefix(w, "P") && strings.HasSuffix(w, "D") {
		num := strings.TrimSuffix(strings.TrimPrefix(w, "P"), "D")
		if n, err := strconv.Atoi(strings.TrimSpace(num)); err == nil && n > 0 {
			if n == 1 {
				return i18n.T("tui.final.quota.daily")
			}
			if n == 7 {
				return i18n.T("tui.final.quota.weekly")
			}
			if n == 30 {
				return i18n.T("tui.final.quota.monthly")
			}
			return i18n.T("tui.final.quota.daysN", n)
		}
	}
	if strings.HasPrefix(w, "P") && strings.HasSuffix(w, "W") {
		num := strings.TrimSuffix(strings.TrimPrefix(w, "P"), "W")
		if n, err := strconv.Atoi(strings.TrimSpace(num)); err == nil && n > 0 {
			if n == 1 {
				return i18n.T("tui.final.quota.weekly")
			}
			return i18n.T("tui.final.quota.weeksN", n)
		}
	}
	if strings.HasPrefix(w, "P") && strings.HasSuffix(w, "M") {
		num := strings.TrimSuffix(strings.TrimPrefix(w, "P"), "M")
		if n, err := strconv.Atoi(strings.TrimSpace(num)); err == nil && n > 0 {
			if n == 1 {
				return i18n.T("tui.final.quota.monthly")
			}
			return i18n.T("tui.final.quota.monthsN", n)
		}
	}
	return ""
}

func quotaPoolTitle(pool providerquota.Pool) string {
	if strings.EqualFold(strings.TrimSpace(pool.ID), "plan") {
		return i18n.T("tui.final.quota.plan")
	}
	if strings.EqualFold(strings.TrimSpace(pool.ID), "credits") {
		return i18n.T("tui.final.quota.credits")
	}
	label := stripControls(strings.TrimSpace(pool.Label), false)
	if strings.EqualFold(strings.TrimSpace(label), "Gemini Models") {
		return i18n.T("tui.final.quota.gemini")
	}
	if strings.EqualFold(strings.TrimSpace(label), "Claude and GPT models") {
		return i18n.T("tui.final.quota.claudeGpt")
	}
	if trimmed := strings.TrimSpace(label); len(trimmed) > 7 && strings.EqualFold(trimmed[len(trimmed)-7:], " weekly") {
		if base := strings.TrimSpace(trimmed[:len(trimmed)-7]); base != "" {
			return base
		}
	}
	return label
}

func quotaWeekday(t time.Time) string {
	switch t.Weekday() {
	case time.Sunday:
		return i18n.T("tui.final.quota.wd.dom")
	case time.Monday:
		return i18n.T("tui.final.quota.wd.seg")
	case time.Tuesday:
		return i18n.T("tui.final.quota.wd.ter")
	case time.Wednesday:
		return i18n.T("tui.final.quota.wd.qua")
	case time.Thursday:
		return i18n.T("tui.final.quota.wd.qui")
	case time.Friday:
		return i18n.T("tui.final.quota.wd.sex")
	case time.Saturday:
		return i18n.T("tui.final.quota.wd.sab")
	default:
		return ""
	}
}

func quotaResetText(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	now := time.Now()
	local := t.Local()
	if !local.After(now) {
		return ""
	}
	ny, nm, nd := now.Date()
	ly, lm, ld := local.Date()
	hm := local.Format("15:04")
	if ny == ly && nm == lm && nd == ld {
		return i18n.T("tui.final.quota.resetAt", hm)
	}
	today := time.Date(ny, nm, nd, 0, 0, 0, 0, now.Location())
	resetDay := time.Date(ly, lm, ld, 0, 0, 0, 0, local.Location())
	diff := int(resetDay.Sub(today).Hours() / 24)
	if diff >= 1 && diff <= 6 {
		return i18n.T("tui.final.quota.resetWeekday", quotaWeekday(local), hm)
	}
	date := local.Format("02/01")
	if i18n.Language() != i18n.PTBR {
		date = local.Format("01/02")
	}
	return i18n.T("tui.final.quota.resetDate", date, hm)
}

func quotaBarText(percent float64) string {
	p := int(math.Round(percent))
	if p < 0 {
		p = 0
	}
	if p > 100 {
		p = 100
	}
	filled := int(math.Round(float64(p) * 20 / 100))
	if p > 0 && filled == 0 {
		filled = 1
	}
	if p < 100 && filled >= 20 {
		filled = 19
	}
	level := contextFillLevel(p).style()
	bar := level.Render(strings.Repeat("█", filled) + strings.Repeat("░", 20-filled))
	return bar
}

func quotaFloatText(v float64) string {
	if math.Trunc(v) == v && math.Abs(v) < 1e12 {
		return strconv.FormatInt(int64(v), 10)
	}
	return strconv.FormatFloat(v, 'f', 2, 64)
}

func quotaMeterLabel(meter providerquota.Meter) string {
	if label := quotaWindowLabel(meter.Window); label != "" {
		return label
	}
	if strings.TrimSpace(meter.Label) != "" {
		return stripControls(strings.TrimSpace(meter.Label), false)
	}
	if strings.TrimSpace(meter.Unit) != "" {
		if strings.EqualFold(strings.TrimSpace(meter.Unit), "credits") {
			return i18n.T("tui.final.quota.credits")
		}
		return stripControls(strings.TrimSpace(meter.Unit), false)
	}
	if strings.TrimSpace(meter.ID) != "" {
		return stripControls(strings.TrimSpace(meter.ID), false)
	}
	return i18n.T("tui.final.quota.usage")
}

func (m model) providerQuotasLines() []string {
	p := m.picker
	if p == nil {
		return []string{i18n.T("tui.final.quota.checking")}
	}
	if len(p.providerQuotas) == 0 {
		if !p.providersReady {
			return []string{i18n.T("tui.final.quota.checking")}
		}
		return []string{i18n.T("tui.final.quota.noneConnected")}
	}
	lines := []string{}
	for _, e := range p.providerQuotas {
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		if e.Loading {
			lines = append(lines, i18n.T("tui.final.quota.checkingName", e.Name))
			continue
		}
		if e.NoInfo {
			lines = append(lines, i18n.T("tui.final.quota.noPlanUsage", e.Name))
			continue
		}
		if strings.TrimSpace(e.Err) != "" {
			lines = append(lines, e.Name+": "+stripControls(strings.TrimSpace(e.Err), false))
			continue
		}
		if e.Snapshot == nil {
			lines = append(lines, i18n.T("tui.final.quota.noPlanUsage", e.Name))
			continue
		}
		visible := []providerquota.Pool{}
		for _, pool := range e.Snapshot.Pools {
			if strings.EqualFold(strings.TrimSpace(pool.State), "unavailable") && len(pool.Meters) == 0 {
				continue
			}
			visible = append(visible, pool)
		}
		if len(visible) == 0 {
			lines = append(lines, i18n.T("tui.final.quota.noPlanUsage", e.Name))
			continue
		}
		lines = append(lines, e.Name)
		for _, pool := range visible {
			title := quotaPoolTitle(pool)
			labels := make([]string, 0, len(pool.Meters))
			for _, meter := range pool.Meters {
				labels = append(labels, quotaMeterLabel(meter))
			}
			poolLines := []string{}
			if len(pool.Meters) == 0 {
				if title != "" {
					lines = append(lines, "  "+title)
				}
				continue
			}
			for i, meter := range pool.Meters {
				label := labels[i]
				if meter.Disabled {
					poolLines = append(poolLines, "  "+qgTheme.muted.Render(i18n.T("tui.final.quota.notNow", label)))
					continue
				}
				if meter.UsedPercent != nil {
					pct := *meter.UsedPercent
					shown := int(math.Round(pct))
					bar := quotaBarText(pct)
					suffix := i18n.T("tui.final.quota.usedPct", shown)
					if reset := quotaResetText(meter.ResetsAt); reset != "" {
						suffix += " · " + reset
					}
					poolLines = append(poolLines, "  "+label+" "+bar+" "+suffix)
					continue
				}
				display := ""
				balance := 0.0
				hasBalance := false
				if meter.Remaining != nil {
					display = quotaFloatText(*meter.Remaining)
					balance = *meter.Remaining
					hasBalance = true
				} else if meter.Used != nil {
					display = quotaFloatText(*meter.Used)
					balance = *meter.Used
					hasBalance = true
				} else if meter.Limit != nil {
					display = quotaFloatText(*meter.Limit)
					balance = *meter.Limit
					hasBalance = true
				}
				value := display
				if hasBalance && balance == 0 && strings.EqualFold(strings.TrimSpace(pool.ID), "credits") {
					continue
				}
				if value == "" {
					if strings.TrimSpace(meter.Status) != "" {
						poolLines = append(poolLines, "  "+label+": "+stripControls(strings.TrimSpace(meter.Status), false))
					} else {
						poolLines = append(poolLines, "  "+i18n.T("tui.final.quota.noData", label))
					}
					continue
				}
				poolLines = append(poolLines, "  "+label+": "+value)
			}
			if len(poolLines) == 0 {
				continue
			}
			if title != "" && (len(pool.Meters) != 1 || len(labels) != 1 || labels[0] != title) {
				lines = append(lines, "  "+title)
			}
			lines = append(lines, poolLines...)
		}
	}
	return lines
}
