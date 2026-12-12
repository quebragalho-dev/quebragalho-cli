package tui

import (
	"os"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/atotto/clipboard"
	"github.com/charmbracelet/x/ansi"

	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

type transcriptSelectionPoint struct {
	bodyY int
	x     int
}

type transcriptSelectionState struct {
	active   bool
	dragging bool
	anchor   transcriptSelectionPoint
	cursor   transcriptSelectionPoint
}

type transcriptRenderInteraction struct {
	mu        sync.Mutex
	selection transcriptSelectionState
	hover     hoverTarget
}

func (s *transcriptRenderInteraction) set(selection transcriptSelectionState, hover hoverTarget) {
	s.mu.Lock()
	s.selection = selection
	s.hover = hover
	s.mu.Unlock()
}

func (s *transcriptRenderInteraction) get() (transcriptSelectionState, hoverTarget) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.selection, s.hover
}

type transcriptSelectableLine struct {
	bodyY          int
	rowIndex       int
	textStart      int
	text           string
	toggle         bool
	live           bool
	permOption     bool
	permChoice     permissionDecision
	specialistCard bool
	specialistID   string
}

type transcriptCopiedMsg struct {
	chars int
	err   error
}

type transcriptCopyStatusExpiredMsg struct {
	seq int
}

type transcriptBodyItemKind int

const (
	transcriptBodyItemTitle transcriptBodyItemKind = iota
	transcriptBodyItemEmpty
	transcriptBodyItemSeparator
	transcriptBodyItemRule
	transcriptBodyItemRow
	transcriptBodyItemPendingPrompt
	transcriptBodyItemPendingInterim
	transcriptBodyItemSpecReview
)

type transcriptBodyItem struct {
	kind              transcriptBodyItemKind
	rowIndex          int
	heightCacheKey    transcriptHeightKey
	heightCacheStable bool
	measure           func(cache *transcriptBodyHeightCache) int
	render            func(startBodyY int) transcriptBodyRenderedItem
	renderRange       func(startBodyY int, start int, end int) transcriptBodyRenderedItem
	settled           *transcriptSettledLayout
}

type transcriptBodyRenderedItem struct {
	lines      []string
	selectable []transcriptSelectableLine
}

type transcriptBodyItemSpan struct {
	kind     transcriptBodyItemKind
	rowIndex int
	startY   int
	height   int
}

type transcriptBodyLayout struct {
	lines      []string
	selectable []transcriptSelectableLine
	settled    []transcriptBodyItemSpan
	spans      []transcriptBodyItemSpan
}

func (l transcriptBodyLayout) String() string {
	return strings.Join(l.lines, "\n")
}

func (l transcriptBodyLayout) spanCount() int {
	return len(l.settled) + len(l.spans)
}

func (l transcriptBodyLayout) spanAt(index int) transcriptBodyItemSpan {
	if index < len(l.settled) {
		return l.settled[index]
	}
	return l.spans[index-len(l.settled)]
}

func (l transcriptBodyLayout) totalLines() int {
	if count := l.spanCount(); count > 0 {
		last := l.spanAt(count - 1)
		return last.startY + last.height
	}
	return len(l.lines)
}

func padTranscriptBodyLines(lines []string, gutter int) []string {
	if gutter <= 0 {
		return lines
	}
	pad := strings.Repeat(" ", gutter)
	for i := range lines {
		lines[i] = pad + lines[i]
	}
	return lines
}

func shiftSelectableX(lines []transcriptSelectableLine, gutter int) []transcriptSelectableLine {
	if gutter <= 0 {
		return lines
	}
	for i := range lines {
		lines[i].textStart += gutter
	}
	return lines
}

func (m model) finalizeTranscriptBodyRow(rendered string, selectable []transcriptSelectableLine, gutter int, startBodyY int) transcriptBodyRenderedItem {
	return m.finalizeTranscriptBodyLines(viewLines(rendered), selectable, gutter, startBodyY)
}

func (m model) finalizeTranscriptBodyLines(lines []string, selectable []transcriptSelectableLine, gutter int, firstBodyY int) transcriptBodyRenderedItem {
	if m.transcriptInteraction != nil {
		m.transcriptSelection, m.hover = m.transcriptInteraction.get()
	}
	lines = padTranscriptBodyLines(lines, gutter)
	shifted := shiftSelectableX(selectable, gutter)
	if m.transcriptSelection.active {
		lines = viewLines(m.renderRenderedSelection(strings.Join(lines, "\n"), shifted, firstBodyY))
	} else if m.hover.kind == hoverTranscript {
		lines = viewLines(m.renderHoverHighlight(strings.Join(lines, "\n"), shifted, firstBodyY))
	}
	return transcriptBodyRenderedItem{lines: lines, selectable: shifted}
}

func (m model) renderHoverHighlight(rendered string, selectable []transcriptSelectableLine, startBodyY int) string {
	index := m.hover.bodyY - startBodyY
	if index < 0 {
		return rendered
	}
	lines := viewLines(rendered)
	if index >= len(lines) {
		return rendered
	}
	matched := false
	for _, line := range selectable {
		if line.bodyY == m.hover.bodyY && (line.specialistCard || line.toggle) {
			matched = true
			break
		}
	}
	if !matched {
		return rendered
	}
	lines[index] = qgTheme.hover.Render(ansi.Strip(lines[index]))
	return strings.Join(lines, "\n")
}

func (m model) transcriptBodyItems(width int, emptyOverlay string, detailed bool) []transcriptBodyItem {
	if m.transcriptInteraction != nil {
		m.transcriptInteraction.set(m.transcriptSelection, m.hover)
	}
	if m.altScreen && !m.fileView.active && !m.pending && m.pendingSpecReview == nil &&
		len(m.queuedMessages) == 0 &&
		m.flushedAny && m.flushed == len(m.transcript) &&
		m.altScreenSettledWidth == width {
		if detailed {
			if m.altScreenSettledDetailed != nil {
				return m.settledDetailedItems(width, emptyOverlay)
			}
		} else if m.altScreenSettledFrontier == m.flushed {
			return m.altScreenSettledItems
		}
	}
	return m.buildTranscriptBodyItems(width, emptyOverlay, detailed)
}

func (m model) settledDetailedItems(width int, emptyOverlay string) []transcriptBodyItem {
	version := len(m.transcript)
	if items, ok := m.altScreenSettledDetailed.load(version, width); ok {
		return items
	}
	return m.altScreenSettledDetailed.store(m.buildTranscriptBodyItems(width, emptyOverlay, true), version, width)
}

func (m model) buildTranscriptBodyItems(width int, emptyOverlay string, detailed bool) []transcriptBodyItem {
	if m.fileView.active {
		return m.fileViewBodyItems(width)
	}
	items := []transcriptBodyItem{}
	contentWidth := transcriptContentWidth(width)
	gutter := transcriptGutter(width)

	if m.titleBarInTranscriptBody() {
		items = append(items, transcriptBlockBodyItem(transcriptBodyItemTitle, -1, m.titleBar(width)))
	}

	previousKind := rowWelcome
	havePreviousKind := false
	if m.transcriptEmpty() && !m.pending {
		if emptyOverlay != "" {
			items = append(items, transcriptBlockBodyItem(transcriptBodyItemEmpty, -1, m.emptyStateWithOverlay(width, emptyOverlay)))
		} else {
			items = append(items, transcriptBlockBodyItem(transcriptBodyItemEmpty, -1, m.emptyState(width)))
		}
	} else {
		shownAny := false
		startIdx := m.flushed
		if detailed {
			startIdx = 0
		}
		useSettledCache := m.altScreen && !detailed &&
			m.altScreenSettledWidth == width &&
			m.altScreenSettledFrontier <= m.flushed
		if useSettledCache {
			items = m.altScreenSettledItems[:len(m.altScreenSettledItems)]
			startIdx = m.altScreenSettledFrontier
		} else if m.altScreen && !detailed {
			startIdx = 0
		}
		rc := buildRowContext(m.transcript[startIdx:])
		renderRowFn := transcriptRowDispatchFn(m.renderTranscriptRow)
		if detailed {
			renderRowFn = transcriptRowDispatchFn(m.renderTranscriptDetailedRow)
		}
		if startIdx > 0 {
			if useSettledCache {
				previousKind, havePreviousKind = m.altScreenSettledPreviousKind, m.altScreenSettledHavePreviousKind
			} else {
				previousKind, havePreviousKind = m.flushedPreviousKind, m.flushedHavePreviousKind
			}
		} else {
			previousKind, havePreviousKind = previousVisibleTranscriptKind(m.transcript, startIdx, rc)
		}
		if useSettledCache {
			shownAny = m.altScreenSettledHavePreviousKind
		}
		flushedAny := m.flushedAny
		if m.altScreen && !detailed && startIdx == 0 {
			flushedAny = false
		}
		specialistSummaryEmitted := useSettledCache && m.altScreenSettledSpecialistSummaryEmitted
		liveRowSeen := false
		for index := startIdx; index < len(m.transcript); index++ {
			row := m.transcript[index]
			if row.kind == rowWelcome || rc.skip(row) {
				continue
			}
			firstVisibleLiveRow := useSettledCache && m.flushedAny && index >= m.flushed && !liveRowSeen
			separatorShownAny := shownAny && !firstVisibleLiveRow
			if isSuccessfulExploreResult(row) {
				groupRows, groupIndices, nextIndex := collectExploreResultGroup(m.transcript, index, rc)
				if len(groupRows) > 0 {
					if (separatorShownAny || flushedAny) && startsTurn(row.kind) {
						items = append(items, transcriptBlankBodyItem())
					}
					if separatorShownAny && havePreviousKind && needsSeparatorBeforeToolCard(previousKind, row.kind) {
						items = append(items, transcriptBlankBodyItem())
					}
					firstRowIndex := groupIndices[0]
					groupRowsCopy := append([]transcriptRow(nil), groupRows...)
					groupIndicesCopy := append([]int(nil), groupIndices...)
					block := m.renderExploreResultGroup(groupRowsCopy, contentWidth, rc)
					items = append(items, transcriptBodyItem{
						kind:              transcriptBodyItemRow,
						rowIndex:          firstRowIndex,
						heightCacheKey:    transcriptBlockBodyHeightCacheKey(transcriptBodyItemRow, block),
						heightCacheStable: true,
						render: func(startBodyY int) transcriptBodyRenderedItem {
							rendered := m.renderExploreResultGroup(groupRowsCopy, contentWidth, rc)
							selectable := make([]transcriptSelectableLine, 0, len(groupIndicesCopy)+1)
							for offset, line := range viewLines(rendered) {
								rowIndex := firstRowIndex
								if offset > 0 && offset-1 < len(groupIndicesCopy) {
									rowIndex = groupIndicesCopy[offset-1]
								}
								if meta, ok := selectableLineFromRenderedLine(rowIndex, startBodyY+offset, line, false); ok {
									selectable = append(selectable, meta)
								}
							}
							return m.finalizeTranscriptBodyRow(rendered, selectable, gutter, startBodyY)
						},
					})
					shownAny = true
					previousKind = row.kind
					havePreviousKind = true
					if firstVisibleLiveRow {
						liveRowSeen = true
					}
					index = nextIndex - 1
					continue
				}
			}
			if (separatorShownAny || flushedAny) && startsTurn(row.kind) {
				if havePreviousKind && shouldRuleBeforeTurn(previousKind, row.kind) {
					items = append(items, transcriptRuleBodyItem(contentWidth, gutter))
				} else {
					items = append(items, transcriptBlankBodyItem())
				}
			}
			if (separatorShownAny || (flushedAny && havePreviousKind)) && previousKind == rowUser && row.kind == rowReasoning {
				items = append(items, transcriptBlankBodyItem())
			}
			if separatorShownAny && havePreviousKind && needsSeparatorBeforeToolCard(previousKind, row.kind) {
				items = append(items, transcriptBlankBodyItem())
			}
			if separatorShownAny && havePreviousKind && row.kind == rowReasoning && isToolCardKind(previousKind) {
				items = append(items, transcriptBlankBodyItem())
			}
			if row.kind == rowSpecialist && !specialistSummaryEmitted {
				specialistSummaryEmitted = true
				specialists := m.specialists.all()
				if len(specialists) == 0 {
					for j := index; j < len(m.transcript); j++ {
						r := m.transcript[j]
						if r.kind != rowSpecialist || r.specialistInfo == nil {
							break
						}
						specialists = append(specialists, *r.specialistInfo)
					}
				}
				summary := renderSpecialistSummary(specialists, m.spinnerGlyph())
				if summary != "" {
					items = append(items, transcriptBlockBodyItem(transcriptBodyItemRow, -1, summary))
					items = append(items, transcriptBlankBodyItem())
				}
			}
			rowIndex, transcriptRow := index, row
			bodyCap := cardBodyMaxLines
			if detailed {
				bodyCap = 0
			}
			heightCacheKey, heightCacheStable := m.transcriptRowBodyHeightCacheKeyOpts(transcriptRow, contentWidth, rc, bodyCap)
			items = append(items, transcriptBodyItem{
				kind:              transcriptBodyItemRow,
				rowIndex:          rowIndex,
				heightCacheKey:    heightCacheKey,
				heightCacheStable: heightCacheStable,
				render: func(startBodyY int) transcriptBodyRenderedItem {
					rendered, selectable := renderRowFn(rowIndex, transcriptRow, contentWidth, rc, startBodyY)
					return m.finalizeTranscriptBodyRow(rendered, selectable, gutter, startBodyY)
				},
			})
			shownAny = true
			previousKind = row.kind
			havePreviousKind = true
			if firstVisibleLiveRow {
				liveRowSeen = true
			}
		}
	}

	if m.pending {
		pendingShowsAssistantText := m.pendingPermission == nil && m.pendingAskUser == nil && strings.TrimSpace(m.streamingTextString()) != ""
		if pendingShowsAssistantText && havePreviousKind && shouldRuleBeforeTurn(previousKind, rowAssistant) {
			items = append(items, transcriptRuleBodyItem(contentWidth, gutter))
		} else {
			items = append(items, transcriptBlankBodyItem())
		}
		switch {
		case m.pendingPermission != nil:
			perm := m.pendingPermission
			items = append(items, transcriptBodyItem{
				kind:              transcriptBodyItemPendingPrompt,
				rowIndex:          -1,
				heightCacheStable: false,
				render: func(startBodyY int) transcriptBodyRenderedItem {
					block, offsets := renderFocusedPermissionPrompt(perm.request, perm.cursor, perm.typing, m.input.Value(), width)
					options := permissionOptions(perm.request)
					selectable := make([]transcriptSelectableLine, 0, len(offsets))
					for index, offset := range offsets {
						if index >= len(options) {
							break
						}
						selectable = append(selectable, transcriptSelectableLine{
							bodyY:      startBodyY + offset,
							rowIndex:   -1,
							permOption: true,
							permChoice: options[index].choice,
						})
					}
					return transcriptBodyRenderedItem{lines: viewLines(block), selectable: selectable}
				},
			})
		case m.pendingAskUser != nil:
		default:
			items = append(items, transcriptBodyItem{
				kind:     transcriptBodyItemPendingInterim,
				rowIndex: -1,
				measure: func(*transcriptBodyHeightCache) int {
					return m.streamingInterimLayout(contentWidth).height
				},
				render: func(startBodyY int) transcriptBodyRenderedItem {
					return m.finalizeTranscriptBodyRow(m.interimBlock(contentWidth), m.renderSelectableStreamingReasoning(contentWidth, startBodyY), gutter, startBodyY)
				},
				renderRange: func(startBodyY int, start int, end int) transcriptBodyRenderedItem {
					return m.renderStreamingInterimRange(contentWidth, gutter, startBodyY, start, end)
				},
			})
		}
	}
	if m.pendingSpecReview != nil {
		items = append(items, transcriptBlankBodyItem())
		items = append(items, transcriptBlockBodyItem(transcriptBodyItemSpecReview, -1, renderFocusedSpecReviewPrompt(*m.pendingSpecReview, width)))
	}
	if queued := m.renderQueuedTranscriptBlock(contentWidth); queued != "" {
		items = append(items, transcriptBlankBodyItem())
		items = append(items, transcriptBlockBodyItem(transcriptBodyItemRow, -1, queued))
	}

	return items
}

func transcriptBlockBodyItem(kind transcriptBodyItemKind, rowIndex int, block string) transcriptBodyItem {
	return transcriptBodyItem{
		kind:              kind,
		rowIndex:          rowIndex,
		heightCacheKey:    transcriptBlockBodyHeightCacheKey(kind, block),
		heightCacheStable: true,
		render: func(int) transcriptBodyRenderedItem {
			return transcriptBodyRenderedItem{lines: viewLines(block)}
		},
	}
}

func transcriptBlankBodyItem() transcriptBodyItem {
	return transcriptBodyItem{
		kind:              transcriptBodyItemSeparator,
		rowIndex:          -1,
		heightCacheKey:    transcriptHeightKey{version: "transcript-body-height:v1:separator", kind: transcriptBodyItemSeparator},
		heightCacheStable: true,
		render: func(int) transcriptBodyRenderedItem {
			return transcriptBodyRenderedItem{lines: []string{""}}
		},
	}
}

func transcriptRuleBodyItem(width int, gutter int) transcriptBodyItem {
	if width < 1 {
		width = 1
	}
	return transcriptBodyItem{
		kind:              transcriptBodyItemRule,
		rowIndex:          -1,
		heightCacheKey:    transcriptHeightKey{version: "transcript-body-height:v1:rule", kind: transcriptBodyItemRule, width: width, gutter: gutter},
		heightCacheStable: true,
		render: func(int) transcriptBodyRenderedItem {
			rule := qgTheme.line.Render(strings.Repeat("─", width))
			return transcriptBodyRenderedItem{lines: padTranscriptBodyLines([]string{rule, ""}, gutter)}
		},
	}
}

func isSuccessfulExploreResult(row transcriptRow) bool {
	return row.kind == rowToolResult && !row.expanded && row.status != tools.StatusError && isExploreTool(toolRowName(row))
}

func collectExploreResultGroup(rows []transcriptRow, start int, rc rowContext) ([]transcriptRow, []int, int) {
	groupRows := []transcriptRow{}
	groupIndices := []int{}
	for index := start; index < len(rows); index++ {
		row := rows[index]
		if row.kind == rowWelcome || rc.skip(row) {
			continue
		}
		if !isSuccessfulExploreResult(row) {
			return groupRows, groupIndices, index
		}
		groupRows = append(groupRows, row)
		groupIndices = append(groupIndices, index)
	}
	return groupRows, groupIndices, len(rows)
}

func (m model) renderExploreResultGroup(rows []transcriptRow, width int, rc rowContext) string {
	if len(rows) == 0 {
		return ""
	}
	opts := cardRenderOptions{bodyCap: cardBodyMaxLines, cwd: m.cwd}
	body := make([]string, 0, len(rows))
	for index, row := range rows {
		marker := "├"
		if index == len(rows)-1 {
			marker = "└"
		}
		key := rcKey(row.runID, row.id)
		body = append(body, exploreCardLine(toolRowName(row), rc.hints[key], rc.args[key], row.detail, width, opts, marker))
	}
	head := qgTheme.green.Bold(true).Render("Explorado")
	return toolCard(head, qgTheme.green.Render("•"), body, "", qgTheme.line, width)
}

func (m model) transcriptBodyItemsFromRows(rows []transcriptRow, width int) []transcriptBodyItem {
	items := []transcriptBodyItem{}
	if len(rows) == 0 {
		items = append(items, transcriptBlockBodyItem(transcriptBodyItemEmpty, -1, "No events in this subagent session."))
		return items
	}
	contentWidth := transcriptContentWidth(width)
	gutter := transcriptGutter(width)
	rc := buildRowContext(rows)
	shownAny := false
	var previousKind rowKind
	havePreviousKind := false
	for index, row := range rows {
		if row.kind == rowWelcome || rc.skip(row) {
			continue
		}
		if shownAny && startsTurn(row.kind) {
			if havePreviousKind && shouldRuleBeforeTurn(previousKind, row.kind) {
				items = append(items, transcriptRuleBodyItem(contentWidth, gutter))
			} else {
				items = append(items, transcriptBlankBodyItem())
			}
		}
		if shownAny && havePreviousKind && previousKind == rowUser && row.kind == rowReasoning {
			items = append(items, transcriptBlankBodyItem())
		}
		rowIndex, transcriptRow := index, row
		heightCacheKey, heightCacheStable := m.transcriptRowBodyHeightCacheKeyOpts(transcriptRow, contentWidth, rc, cardBodyMaxLines)
		items = append(items, transcriptBodyItem{
			kind:              transcriptBodyItemRow,
			rowIndex:          rowIndex,
			heightCacheKey:    heightCacheKey,
			heightCacheStable: heightCacheStable,
			render: func(startBodyY int) transcriptBodyRenderedItem {
				rendered, selectable := m.renderTranscriptRow(rowIndex, transcriptRow, contentWidth, rc, startBodyY)
				return m.finalizeTranscriptBodyRow(rendered, selectable, gutter, startBodyY)
			},
		})
		shownAny = true
		previousKind = row.kind
		havePreviousKind = true
	}
	return items
}

func layoutTranscriptBodyItems(items []transcriptBodyItem) transcriptBodyLayout {
	layout := transcriptBodyLayout{}
	for _, item := range items {
		startY := len(layout.lines)
		rendered := renderTranscriptBodyItem(item, startY)
		layout.lines = append(layout.lines, rendered.lines...)
		layout.selectable = append(layout.selectable, rendered.selectable...)
		layout.spans = append(layout.spans, transcriptBodyItemSpan{
			kind:     item.kind,
			rowIndex: item.rowIndex,
			startY:   startY,
			height:   len(rendered.lines),
		})
	}
	return layout
}

func measureTranscriptBodyItems(items []transcriptBodyItem, cache *transcriptBodyHeightCache) transcriptBodyLayout {
	cache.reserve(len(items))
	layout := transcriptBodyLayout{}
	startY := 0
	if settled := settledLayoutPrefix(items); settled != nil {
		layout.settled = settled.measure(items[:settled.count], cache)
		if count := len(layout.settled); count > 0 {
			last := layout.settled[count-1]
			startY = last.startY + last.height
		}
		items = items[settled.count:]
	}
	for _, item := range items {
		height := transcriptBodyItemHeight(item, cache)
		layout.spans = append(layout.spans, transcriptBodyItemSpan{
			kind:     item.kind,
			rowIndex: item.rowIndex,
			startY:   startY,
			height:   height,
		})
		startY += height
	}
	return layout
}

func layoutVisibleTranscriptBodyItems(items []transcriptBodyItem, metrics transcriptBodyLayout, window transcriptViewportWindow) transcriptBodyLayout {
	layout := transcriptBodyLayout{settled: metrics.settled, spans: metrics.spans}
	if window.end <= window.start {
		return layout
	}
	count := minInt(len(items), metrics.spanCount())
	first := sort.Search(count, func(index int) bool {
		span := metrics.spanAt(index)
		return span.startY+span.height > window.start
	})
	for index := first; index < count; index++ {
		span := metrics.spanAt(index)
		if span.startY >= window.end {
			break
		}
		localStart := clampInt(window.start-span.startY, 0, span.height)
		localEnd := clampInt(window.end-span.startY, localStart, span.height)
		var rendered transcriptBodyRenderedItem
		if items[index].renderRange != nil {
			rendered = items[index].renderRange(span.startY, localStart, localEnd)
			layout.lines = append(layout.lines, rendered.lines...)
		} else {
			rendered = renderTranscriptBodyItem(items[index], span.startY)
			localStart = clampInt(localStart, 0, len(rendered.lines))
			localEnd = clampInt(localEnd, localStart, len(rendered.lines))
			layout.lines = append(layout.lines, rendered.lines[localStart:localEnd]...)
		}
		for _, line := range rendered.selectable {
			if line.bodyY >= window.start && line.bodyY < window.end {
				layout.selectable = append(layout.selectable, line)
			}
		}
	}
	return layout
}

func transcriptBodyItemHeight(item transcriptBodyItem, cache *transcriptBodyHeightCache) int {
	if item.measure != nil {
		return item.measure(cache)
	}
	if item.heightCacheStable {
		if height, ok := cache.get(item.heightCacheKey); ok {
			return height
		}
	}
	rendered := renderTranscriptBodyItem(item, 0)
	height := len(rendered.lines)
	if item.heightCacheStable {
		cache.set(item.heightCacheKey, height)
	}
	return height
}

func renderTranscriptBodyItem(item transcriptBodyItem, startBodyY int) transcriptBodyRenderedItem {
	if item.render == nil {
		return transcriptBodyRenderedItem{}
	}
	return item.render(startBodyY)
}

func transcriptBlockBodyHeightCacheKey(kind transcriptBodyItemKind, block string) transcriptHeightKey {
	return transcriptHeightKey{version: "transcript-body-block-height-v1", kind: kind, block: block}
}

type rowRenderFn func(transcriptRow, int, rowContext) string

type transcriptRowDispatchFn func(int, transcriptRow, int, rowContext, int) (string, []transcriptSelectableLine)

func (m model) transcriptRowBodyHeightCacheKeyOpts(row transcriptRow, width int, rc rowContext, bodyCap int) (transcriptHeightKey, bool) {
	opts := cardRenderOptions{bodyCap: bodyCap, cwd: m.cwd}
	rowKey, stable := m.renderRowCacheKey(row, width, rc, opts, false)
	if !stable {
		return transcriptHeightKey{}, false
	}
	return transcriptHeightKey{version: "transcript-body-row-height-v1", kind: transcriptBodyItemRow, row: rowKey}, stable
}

func (m model) renderTranscriptRow(rowIndex int, row transcriptRow, width int, rc rowContext, startBodyY int) (string, []transcriptSelectableLine) {
	opts := cardRenderOptions{bodyCap: cardBodyMaxLines, cwd: m.cwd}
	return m.renderTranscriptRowFn(rowIndex, row, width, rc, startBodyY, m.renderRow, opts)
}

func (m model) renderTranscriptDetailedRow(rowIndex int, row transcriptRow, width int, rc rowContext, startBodyY int) (string, []transcriptSelectableLine) {
	opts := cardRenderOptions{bodyCap: 0, cwd: m.cwd}
	return m.renderTranscriptRowFn(rowIndex, row, width, rc, startBodyY, m.renderRowDetailed, opts)
}

func (m model) renderTranscriptRowFn(rowIndex int, row transcriptRow, width int, rc rowContext, startBodyY int, renderFn rowRenderFn, toolOpts cardRenderOptions) (string, []transcriptSelectableLine) {
	switch row.kind {
	case rowUser:
		return m.renderSelectableUserRow(rowIndex, row, width, startBodyY)
	case rowAssistant:
		return m.renderSelectableAssistantRow(rowIndex, row, width, startBodyY)
	case rowReasoning:
		return m.renderSelectableReasoningRow(rowIndex, row, width, startBodyY)
	case rowSystem, rowError, rowToolCall, rowPermission, rowAskUser:
		return m.renderSelectableRenderedRowFn(rowIndex, row, width, rc, startBodyY, renderFn)
	case rowToolResult:
		return m.renderSelectableToolResultRowFn(rowIndex, row, width, rc, startBodyY, renderFn, toolOpts)
	case rowSpecialist:
		return m.renderSelectableSpecialistRowFn(rowIndex, row, width, rc, startBodyY, renderFn)
	default:
		rendered := renderFn(row, width, rc)
		if rendered == "" {
			return "", nil
		}
		selectable := selectableLinesFromRendered(rowIndex, rendered, startBodyY, 0)
		return rendered, selectable
	}
}

func (m model) renderSelectableToolResultRowFn(rowIndex int, row transcriptRow, width int, rc rowContext, startBodyY int, renderFn rowRenderFn, opts cardRenderOptions) (string, []transcriptSelectableLine) {
	rendered := renderFn(row, width, rc)
	if rendered == "" {
		return "", nil
	}
	allLines := viewLines(rendered)
	header := transcriptSelectableLine{bodyY: startBodyY, rowIndex: rowIndex, toggle: toolResultCanToggle(row, width, rc, opts)}
	if len(allLines) > 0 {
		if meta, ok := selectableLineFromRenderedLine(rowIndex, startBodyY, allLines[0], false); ok {
			header.text = meta.text
			header.textStart = meta.textStart
		}
	}
	selectable := []transcriptSelectableLine{header}
	selectable = append(selectable, selectableLinesFromRendered(rowIndex, rendered, startBodyY, 1)...)
	return rendered, selectable
}

func toolResultCanToggle(row transcriptRow, width int, rc rowContext, opts cardRenderOptions) bool {
	name := toolRowName(row)
	if opts.bodyCap <= 0 || toolCardAlwaysExpands(name) {
		return false
	}
	failed := row.status == tools.StatusError
	if !failed && looksLikeRedundantConfirmation(row.detail) {
		return false
	}
	collapsedFooter := ""
	if failed || (!isExploreTool(name) && !isLocalControlTool(name)) {
		collapsedFooter = collapsedToolFooter(row.detail)
	}
	if collapsedFooter != "" && !row.expanded {
		return true
	}
	if collapsedFooter == "" && !isExploreTool(name) {
		return false
	}
	bodyOpts := opts
	bodyOpts.expanded = row.expanded
	body := toolCardBody(name, rc.hints[rcKey(row.runID, row.id)], rc.args[rcKey(row.runID, row.id)], row.detail, width, bodyOpts, failed)
	if collapsedFooter != "" && row.expanded && body.footer == "" {
		return true
	}
	return body.canToggle
}

func (m model) renderSelectableRenderedRowFn(rowIndex int, row transcriptRow, width int, rc rowContext, startBodyY int, renderFn rowRenderFn) (string, []transcriptSelectableLine) {
	rendered := renderFn(row, width, rc)
	if rendered == "" {
		return "", nil
	}
	selectable := selectableLinesFromRendered(rowIndex, rendered, startBodyY, 0)
	return rendered, selectable
}

func selectableLinesFromRendered(rowIndex int, rendered string, startBodyY int, skipLeading int) []transcriptSelectableLine {
	lines := viewLines(rendered)
	boxed := renderedLinesHaveBoxBorder(lines)
	selectable := make([]transcriptSelectableLine, 0, len(lines))
	for index, line := range lines {
		if index < skipLeading {
			continue
		}
		meta, ok := selectableLineFromRenderedLine(rowIndex, startBodyY+index, line, boxed)
		if ok {
			selectable = append(selectable, meta)
		}
	}
	return selectable
}

func selectableLineFromRenderedLine(rowIndex int, bodyY int, rendered string, boxed bool) (transcriptSelectableLine, bool) {
	text := ansi.Strip(rendered)
	if isTranscriptStructuralLine(text) {
		return transcriptSelectableLine{}, false
	}

	textStart := 0
	if strings.HasPrefix(text, "│ ") {
		textStart = lipgloss.Width("│ ")
		text = strings.TrimPrefix(text, "│ ")
		if boxed && strings.HasSuffix(text, " │") {
			text = strings.TrimSuffix(text, " │")
		}
	}
	for _, prefix := range []string{"  ├ ", "  └ ", "  │ "} {
		if strings.HasPrefix(text, prefix) {
			textStart += lipgloss.Width(prefix)
			text = strings.TrimPrefix(text, prefix)
			break
		}
	}
	text = strings.TrimRight(text, " ")
	if strings.TrimSpace(text) == "" {
		return transcriptSelectableLine{}, false
	}
	return transcriptSelectableLine{
		bodyY:     bodyY,
		rowIndex:  rowIndex,
		textStart: textStart,
		text:      text,
	}, true
}

func renderedLinesHaveBoxBorder(lines []string) bool {
	hasTop := false
	hasBottom := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(ansi.Strip(line))
		if strings.HasPrefix(trimmed, "╭") && strings.HasSuffix(trimmed, "╮") {
			hasTop = true
		}
		if strings.HasPrefix(trimmed, "╰") && strings.HasSuffix(trimmed, "╯") {
			hasBottom = true
		}
	}
	return hasTop && hasBottom
}

func isTranscriptStructuralLine(text string) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return true
	}
	for _, r := range trimmed {
		switch r {
		case '╭', '╮', '╰', '╯', '┌', '┐', '└', '┘', '─', '━':
			continue
		default:
			return false
		}
	}
	return true
}

func (m model) renderRenderedSelection(rendered string, selectable []transcriptSelectableLine, startBodyY int) string {
	if len(selectable) == 0 {
		return rendered
	}
	byY := make(map[int]transcriptSelectableLine, len(selectable))
	for _, line := range selectable {
		if line.text == "" || line.permOption {
			continue
		}
		byY[line.bodyY] = line
	}
	lines := viewLines(rendered)
	for index, line := range lines {
		meta, ok := byY[startBodyY+index]
		if !ok {
			continue
		}
		lines[index] = m.renderTranscriptSelectableStyledLine(meta, line)
	}
	return strings.Join(lines, "\n")
}

func (m model) renderTranscriptSelectableStyledLine(line transcriptSelectableLine, styledLine string) string {
	start, end, ok := m.selectedColumnsForTranscriptLine(line)
	if !ok {
		return styledLine
	}
	absoluteStart := line.textStart + start
	absoluteEnd := line.textStart + end
	lineWidth := ansi.StringWidth(styledLine)
	absoluteStart = clampInt(absoluteStart, 0, lineWidth)
	absoluteEnd = clampInt(absoluteEnd, absoluteStart, lineWidth)
	prefix := ansi.Cut(styledLine, 0, absoluteStart)
	selected := ansi.Strip(ansi.Cut(styledLine, absoluteStart, absoluteEnd))
	suffix := ansi.Cut(styledLine, absoluteEnd, lineWidth)
	return prefix + qgTheme.selection.Render(selected) + suffix
}

func (m model) renderSelectableSpecialistRowFn(rowIndex int, row transcriptRow, width int, rc rowContext, startBodyY int, renderFn rowRenderFn) (string, []transcriptSelectableLine) {
	rendered := renderFn(row, width, rc)
	if rendered == "" || row.specialistInfo == nil {
		return "", nil
	}
	lines := viewLines(rendered)
	boxed := renderedLinesHaveBoxBorder(lines)
	selectable := make([]transcriptSelectableLine, len(lines))
	for i := range lines {
		sl := transcriptSelectableLine{
			bodyY:          startBodyY + i,
			rowIndex:       rowIndex,
			specialistCard: true,
			specialistID:   row.specialistInfo.childSessionID,
		}
		if meta, ok := selectableLineFromRenderedLine(rowIndex, startBodyY+i, lines[i], boxed); ok {
			sl.text = meta.text
			sl.textStart = meta.textStart
		}
		selectable[i] = sl
	}
	return rendered, selectable
}

func (m model) renderSelectableUserRow(rowIndex int, row transcriptRow, width int, startBodyY int) (string, []transcriptSelectableLine) {
	contentWidth := userPromptContentWidth(width)
	wrapped := wrapPlainText(row.text, maxInt(1, contentWidth))
	firstTextLine := 1
	if renderUserAttachmentSummary(row.attachments) != "" {
		firstTextLine = 2
	}
	selectable := make([]transcriptSelectableLine, 0, len(wrapped))
	for index, line := range wrapped {
		meta := transcriptSelectableLine{
			bodyY:     startBodyY + index + firstTextLine,
			rowIndex:  rowIndex,
			textStart: lipgloss.Width(userPromptPrefix),
			text:      line,
		}
		selectable = append(selectable, meta)
	}
	return m.renderRow(row, width, rowContext{}), selectable
}

func (m model) renderSelectableAssistantRow(rowIndex int, row transcriptRow, width int, startBodyY int) (string, []transcriptSelectableLine) {
	tableMeasure := width
	measure := assistantMeasure(width)
	textStart := 0
	wrapped := renderAssistantMarkdownText(row.text, measure, tableMeasure, true)
	selectable := make([]transcriptSelectableLine, 0, len(wrapped))
	for index, line := range wrapped {
		plainLine := stripMarkdownRenderControls(line)
		meta := transcriptSelectableLine{
			bodyY:     startBodyY + index,
			rowIndex:  rowIndex,
			textStart: textStart,
			text:      plainLine,
		}
		selectable = append(selectable, meta)
	}
	return m.renderRow(row, width, rowContext{}), selectable
}

func (m model) renderSelectableReasoningRow(rowIndex int, row transcriptRow, width int, startBodyY int) (string, []transcriptSelectableLine) {
	lines, selectable := m.renderSelectableReasoningBlock(rowIndex, row.text, row.expanded, false, row.turnElapsed, width, startBodyY)
	return strings.Join(lines, "\n"), selectable
}

func (m model) renderSelectableStreamingReasoning(width int, startBodyY int) []transcriptSelectableLine {
	_, selectable := m.renderSelectableReasoningBlock(-1, m.streamingReasoningString(), m.streamingReasoningExpanded, true, 0, width, startBodyY)
	for index := range selectable {
		selectable[index].live = true
	}
	return selectable
}

func (m model) renderSelectableReasoningBlock(rowIndex int, text string, expanded bool, running bool, elapsed time.Duration, width int, startBodyY int) ([]string, []transcriptSelectableLine) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, nil
	}
	headerPlain := reasoningHeaderText(text, expanded, running, elapsed)
	header := reasoningHeaderLine(text, expanded, running, elapsed)
	headerMeta := transcriptSelectableLine{
		bodyY:     startBodyY,
		rowIndex:  rowIndex,
		textStart: 0,
		text:      headerPlain,
		toggle:    true,
	}
	headerRendered := header
	lines := []string{headerRendered}
	selectable := []transcriptSelectableLine{headerMeta}
	if expanded {
		renderedLines := renderReasoningBodyLines(text, width)
		plainLines := renderAssistantMarkdownPlainText(text, maxInt(16, sayMeasure(width)-2), maxInt(16, sayMeasure(width)-2))
		bodyOffset := 1
		if running {
			if bodyCap := m.liveReasoningBodyCap(); bodyCap > 0 && len(renderedLines) > bodyCap {
				hidden := len(renderedLines) - bodyCap
				selectable = append(selectable, transcriptSelectableLine{bodyY: startBodyY + 1, rowIndex: rowIndex, textStart: 2})
				lines = append(lines, fitStyledLine("  "+reasoningHiddenMarker(hidden), width))
				renderedLines = renderedLines[hidden:]
				if hidden < len(plainLines) {
					plainLines = plainLines[hidden:]
				} else {
					plainLines = nil
				}
				bodyOffset = 2
			}
		}
		for index, line := range renderedLines {
			plainLine := ""
			if index < len(plainLines) {
				plainLine = plainLines[index]
			}
			meta := transcriptSelectableLine{
				bodyY:     startBodyY + index + bodyOffset,
				rowIndex:  rowIndex,
				textStart: 2,
				text:      plainLine,
			}
			selectable = append(selectable, meta)
			rendered := styleAssistantMarkdownLine(line, qgTheme.sayText)
			lines = append(lines, fitStyledLine("  "+rendered, width))
		}
	}
	return lines, selectable
}

func (m model) selectedColumnsForTranscriptLine(line transcriptSelectableLine) (int, int, bool) {
	if !m.transcriptSelection.active {
		return 0, 0, false
	}
	startPoint, endPoint := orderedTranscriptSelectionPoints(m.transcriptSelection.anchor, m.transcriptSelection.cursor)
	if line.bodyY < startPoint.bodyY || line.bodyY > endPoint.bodyY {
		return 0, 0, false
	}
	lineStart := line.textStart
	lineEnd := line.textStart + lipgloss.Width(line.text)
	start := lineStart
	end := lineEnd
	if line.bodyY == startPoint.bodyY {
		start = clampInt(startPoint.x, lineStart, lineEnd)
	}
	if line.bodyY == endPoint.bodyY {
		end = clampInt(endPoint.x, lineStart, lineEnd)
	}
	if end <= start {
		return 0, 0, false
	}
	return start - line.textStart, end - line.textStart, true
}

func orderedTranscriptSelectionPoints(a transcriptSelectionPoint, b transcriptSelectionPoint) (transcriptSelectionPoint, transcriptSelectionPoint) {
	if a.bodyY < b.bodyY || a.bodyY == b.bodyY && a.x <= b.x {
		return a, b
	}
	return b, a
}

func splitPlainAtDisplayWidth(text string, width int) (string, string) {
	if width <= 0 {
		return "", text
	}
	used := 0
	for index, glyph := range text {
		glyphWidth := lipgloss.Width(string(glyph))
		if used+glyphWidth > width {
			return text[:index], text[index:]
		}
		used += glyphWidth
	}
	return text, ""
}

func (m model) transcriptHitTestSource() (header string, items []transcriptBodyItem, width int) {
	if m.transcriptDetailed {
		width = chatWidth(m.width)
		header = detailedTranscriptHeader(width) + "\n" + qgTheme.line.Render(strings.Repeat("-", width))
		items = m.transcriptBodyItems(width, "", true)
		return
	}
	if m.subchat.active {
		width = chatWidth(m.width)
		return renderSubchatNavBar(m.subchat.childSessionTitle, width), m.transcriptBodyItemsFromRows(m.subchat.childRows, width), width
	}
	width = m.chatColumnWidth()
	return m.pinnedTitleBar(width), m.transcriptBodyItems(width, "", false), width
}

func (m model) transcriptHitTestBlocked() bool {
	return !m.altScreen || m.height <= 0 || m.setup.visible || m.mcpAddWizard != nil ||
		m.mcpManager != nil || m.picker != nil || m.providerPanel != nil || m.renamePrompt != nil || m.terminalAttach != nil || m.suggestionsActive()
}

func (m model) transcriptHitTestLayout() (frame transcriptFrameLayout, window transcriptViewportWindow, layout transcriptBodyLayout) {
	header, items, width := m.transcriptHitTestSource()
	footer := m.footerView(width)
	if m.transcriptDetailed {
		footer = m.detailedTranscriptFooter(width)
	}
	frame = m.scrollableTranscriptFrame(header, footer)
	metrics := measureTranscriptBodyItems(items, m.transcriptBodyHeights)
	window = transcriptViewportForLayout(metrics, frame, m.chatScrollOffset).window()
	layout = layoutVisibleTranscriptBodyItems(items, metrics, window)
	return frame, window, layout
}

func (m model) transcriptLineAtMouse(msg tea.MouseMsg) (transcriptSelectableLine, bool) {
	if m.transcriptHitTestBlocked() {
		return transcriptSelectableLine{}, false
	}
	frame, window, layout := m.transcriptHitTestLayout()
	_, localY, ok := frame.bodyRect.local(mouseX(msg), mouseY(msg))
	if !ok {
		return transcriptSelectableLine{}, false
	}
	bodyY := window.start + localY
	for _, line := range layout.selectable {
		if line.bodyY != bodyY {
			continue
		}
		if mouseX(msg) < 0 {
			return transcriptSelectableLine{}, false
		}
		return line, true
	}
	return transcriptSelectableLine{}, false
}

func (m model) nearestTranscriptLineAtMouse(msg tea.MouseMsg) (transcriptSelectableLine, bool) {
	if line, ok := m.transcriptLineAtMouse(msg); ok {
		return line, true
	}
	if m.transcriptHitTestBlocked() {
		return transcriptSelectableLine{}, false
	}
	frame, window, layout := m.transcriptHitTestLayout()
	_, localY, ok := frame.bodyRect.local(mouseX(msg), mouseY(msg))
	if !ok || mouseX(msg) < 0 {
		return transcriptSelectableLine{}, false
	}
	return nearestTranscriptSelectableAt(layout, window.start+localY)
}

func nearestTranscriptSelectableAt(layout transcriptBodyLayout, targetBodyY int) (transcriptSelectableLine, bool) {
	best := transcriptSelectableLine{}
	bestDist := -1
	found := false
	for _, line := range layout.selectable {
		dist := line.bodyY - targetBodyY
		if dist < 0 {
			dist = -dist
		}
		if !found || dist < bestDist {
			best, bestDist, found = line, dist, true
		}
	}
	return best, found
}

func (m model) transcriptEdgeScrollDelta(msg tea.MouseMsg) (int, bool) {
	if m.transcriptHitTestBlocked() {
		return 0, false
	}
	frame, _, _ := m.transcriptHitTestLayout()
	x, y := mouseX(msg), mouseY(msg)
	if x < frame.bodyRect.x || x >= frame.bodyRect.x+frame.bodyRect.width {
		return 0, false
	}
	if y < frame.bodyRect.y {
		return chatWheelScrollLines, true
	}
	if y >= frame.bodyRect.y+frame.bodyRect.height {
		return -chatWheelScrollLines, true
	}
	return 0, false
}

func (m model) dragToEdgeScroll(delta int, x int) model {
	m = m.scrollChat(delta)
	_, window, layout := m.transcriptHitTestLayout()
	target := window.start
	if delta < 0 {
		target = window.start + window.height - 1
	}
	if line, ok := nearestTranscriptSelectableAt(layout, target); ok {
		m.transcriptSelection.cursor = transcriptSelectionPointForMouse(line, x)
	}
	return m
}

func dragEdgeScrollTickCmd(seq int) tea.Cmd {
	return tea.Tick(dragEdgeScrollInterval, func(time.Time) tea.Msg {
		return dragEdgeScrollTickMsg{seq: seq}
	})
}

func (m model) startEdgeScroll(direction int, x int) (model, tea.Cmd) {
	step := dragEdgeScrollStep
	if direction < 0 {
		step = -step
	}
	if m.edgeScrollDelta == step {
		m.edgeScrollMouseX = x
		return m, nil
	}
	m = m.dragToEdgeScroll(step, x)
	m.edgeScrollDelta = step
	m.edgeScrollMouseX = x
	m.edgeScrollSeq++
	return m, dragEdgeScrollTickCmd(m.edgeScrollSeq)
}

func (m model) stopEdgeScroll() model {
	if m.edgeScrollDelta == 0 {
		return m
	}
	m.edgeScrollDelta = 0
	m.edgeScrollSeq++
	return m
}

func transcriptSelectionPointForMouse(line transcriptSelectableLine, x int) transcriptSelectionPoint {
	lineEnd := line.textStart + lipgloss.Width(line.text)
	return transcriptSelectionPoint{
		bodyY: line.bodyY,
		x:     clampInt(x, line.textStart, lineEnd),
	}
}

func (m model) handleTranscriptSelectionMouse(msg tea.MouseMsg) (model, tea.Cmd, bool) {
	switch {
	case mouseLeftPress(msg):
		line, ok := m.transcriptLineAtMouse(msg)
		if !ok {
			if m.transcriptSelection.active {
				m.transcriptSelection = transcriptSelectionState{}
				return m, nil, true
			}
			return m, nil, false
		}
		if line.permOption && (m.pendingPermission == nil || !m.pendingPermission.typing) {
			next, cmd := m.resolvePermission(line.permChoice)
			return next.(model), cmd, true
		}
		if line.specialistCard {
			title := m.specialistTitleFor(line.specialistID)
			if errMsg := m.subchat.enter(m.sessionStore, line.specialistID, title, m.chatScrollOffset); errMsg != "" {
				m = m.appendSystemNotice(errMsg)
			}
			m.chatScrollOffset = 0
			m = m.clearHover()
			return m, nil, true
		}
		if line.toggle {
			if line.live {
				m.streamingReasoningExpanded = !m.streamingReasoningExpanded
			} else {
				m = m.toggleTranscriptRow(line.rowIndex)
			}
			return m, nil, true
		}
		point := transcriptSelectionPointForMouse(line, mouseX(msg))
		m.copyStatus = ""
		m.transcriptSelection = transcriptSelectionState{active: true, dragging: true, anchor: point, cursor: point}
		m = m.stopEdgeScroll()
		return m, nil, true
	case mouseMotion(msg):
		if !m.transcriptSelection.dragging || mouseEvent(msg).Button == tea.MouseNone {
			return m, nil, false
		}
		if line, ok := m.transcriptLineAtMouse(msg); ok {
			m.transcriptSelection.cursor = transcriptSelectionPointForMouse(line, mouseX(msg))
			m = m.stopEdgeScroll()
			return m, nil, true
		}
		delta, ok := m.transcriptEdgeScrollDelta(msg)
		if !ok {
			m = m.stopEdgeScroll()
			return m, nil, true
		}
		if m.reducedMotion {
			m = m.dragToEdgeScroll(delta, mouseX(msg))
			return m, nil, true
		}
		direction := 1
		if delta < 0 {
			direction = -1
		}
		var cmd tea.Cmd
		m, cmd = m.startEdgeScroll(direction, mouseX(msg))
		return m, cmd, true
	case mouseRelease(msg):
		if !m.transcriptSelection.active {
			return m, nil, false
		}
		m = m.stopEdgeScroll()
		if line, ok := m.transcriptLineAtMouse(msg); ok {
			m.transcriptSelection.cursor = transcriptSelectionPointForMouse(line, mouseX(msg))
		}
		text := m.selectedTranscriptText()
		if strings.TrimSpace(text) == "" {
			m.transcriptSelection = transcriptSelectionState{}
			return m, nil, true
		}
		m.transcriptSelection.dragging = false
		return m, copyTranscriptSelectionCmd(text), true
	default:
		return m, nil, false
	}
}

func (m model) toggleTranscriptRow(rowIndex int) model {
	if rowIndex < 0 || rowIndex >= len(m.transcript) {
		return m
	}
	switch m.transcript[rowIndex].kind {
	case rowReasoning, rowToolResult:
		m.transcript[rowIndex].expanded = !m.transcript[rowIndex].expanded
		if rowIndex < m.flushed {
			m.altScreenSettledWidth = 0
		}
	}
	return m
}

func (m model) selectedTranscriptText() string {
	_, items, _ := m.transcriptHitTestSource()
	layout := layoutTranscriptBodyItems(items)
	parts := []string{}
	for _, line := range layout.selectable {
		start, end, ok := m.selectedColumnsForTranscriptLine(line)
		if !ok {
			continue
		}
		before, rest := splitPlainAtDisplayWidth(line.text, start)
		_ = before
		selected, _ := splitPlainAtDisplayWidth(rest, end-start)
		parts = append(parts, selected)
	}
	return strings.Join(parts, "\n")
}

func clipboardSafeText(text string) string {
	if !strings.ContainsFunc(text, unsafeClipboardRune) {
		return text
	}
	var out strings.Builder
	out.Grow(len(text))
	for _, r := range text {
		if unsafeClipboardRune(r) {
			continue
		}
		out.WriteRune(r)
	}
	return out.String()
}

func unsafeClipboardRune(r rune) bool {
	if r == '\n' || r == '\t' {
		return false
	}
	return r < 0x20 || r == 0x7f
}

func copyTranscriptSelectionCmd(text string) tea.Cmd {
	text = clipboardSafeText(text)
	return func() tea.Msg {
		if err := clipboard.WriteAll(text); err != nil {
			if _, oscErr := os.Stdout.WriteString(ansi.SetSystemClipboard(text)); oscErr != nil {
				return transcriptCopiedMsg{err: err}
			}
		}
		return transcriptCopiedMsg{chars: utf8.RuneCountInString(text)}
	}
}
