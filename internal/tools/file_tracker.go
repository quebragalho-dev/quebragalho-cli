package tools

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

var ErrFileChangedOnDisk = errors.New("the file changed on disk since you last read it")

type FileVersion struct {
	Hash  string
	Size  int64
	MTime time.Time
}

type FileTracker struct {
	mu          sync.Mutex
	versions    map[string]FileVersion
	seen        map[string]fileObservation
	created     []string
	createdSeen map[string]bool
}

func NewFileTracker() *FileTracker {
	return &FileTracker{
		versions: make(map[string]FileVersion),
		seen:     make(map[string]fileObservation),
	}
}

type lineRange struct {
	start int
	end   int
}

type fileObservation struct {
	whole      bool
	total      int
	ranges     []lineRange
	totalBytes int
	byteRanges []lineRange
}

type pendingFileObservation struct {
	path     string
	output   string
	hash     string
	start    int
	end      int
	total    int
	byteMode bool
}

func (tracker *FileTracker) Record(absPath string, content []byte, info os.FileInfo) {
	tracker.RecordHash(absPath, HashContent(content), info)
}

func (tracker *FileTracker) RecordHash(absPath string, hash string, info os.FileInfo) {
	if tracker == nil {
		return
	}
	version := FileVersion{Hash: hash}
	if info != nil {
		version.Size = info.Size()
		version.MTime = info.ModTime()
	}
	tracker.mu.Lock()
	if previous, ok := tracker.versions[absPath]; !ok || previous.Hash != hash {
		delete(tracker.seen, absPath)
	}
	tracker.versions[absPath] = version
	tracker.mu.Unlock()
}

func (tracker *FileTracker) RecordSeenRange(absPath string, start, end, total int) {
	if tracker == nil || start < 1 {
		return
	}
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	observation := tracker.seen[absPath]
	if total == 0 {
		observation.whole = true
		observation.ranges = nil
		tracker.seen[absPath] = observation
		return
	}
	if end < start {
		return
	}
	if observation.total != 0 && observation.total != total {
		observation = fileObservation{}
	}
	observation.total = total
	if start == 1 && end >= total {
		observation.whole = true
		observation.ranges = nil
		tracker.seen[absPath] = observation
		return
	}
	observation.ranges = append(observation.ranges, lineRange{start: start, end: end})
	tracker.seen[absPath] = observation
}

func (tracker *FileTracker) RecordSeenBytes(absPath string, start, end, total int) {
	if tracker == nil || start < 0 || end < start || total < 0 || end > total {
		return
	}
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	observation := tracker.seen[absPath]
	if total == 0 {
		observation.whole = true
		observation.byteRanges = nil
		tracker.seen[absPath] = observation
		return
	}
	if observation.totalBytes != 0 && observation.totalBytes != total {
		observation = fileObservation{}
	}
	observation.totalBytes = total
	if start == 0 && end >= total {
		observation.whole = true
		observation.byteRanges = nil
		tracker.seen[absPath] = observation
		return
	}
	observation.byteRanges = append(observation.byteRanges, lineRange{start: start, end: end})
	tracker.seen[absPath] = observation
}

func (tracker *FileTracker) RecordEdit(absPath string, before, after []byte, info os.FileInfo) {
	if tracker == nil {
		return
	}
	firstLine, lastLineBefore, lineDelta := changedLineSpan(string(before), string(after))
	firstByte, lastByteBefore, byteDelta := changedByteSpan(before, after)

	tracker.mu.Lock()
	defer tracker.mu.Unlock()

	version := FileVersion{Hash: HashContent(after)}
	if info != nil {
		version.Size = info.Size()
		version.MTime = info.ModTime()
	}
	tracker.versions[absPath] = version

	observation, tracked := tracker.seen[absPath]
	if !tracked {
		return
	}
	if seenWhole(observation) {
		observation.whole = true
		observation.ranges = nil
		observation.byteRanges = nil
		observation.total = countLines(after)
		observation.totalBytes = len(after)
		tracker.seen[absPath] = observation
		return
	}

	kept := make([]lineRange, 0, len(observation.ranges)+1)
	for _, seen := range observation.ranges {
		if end := min(seen.end, firstLine-1); seen.start <= end {
			kept = append(kept, lineRange{start: seen.start, end: end})
		}
		if start := max(seen.start, lastLineBefore+1); start <= seen.end {
			kept = append(kept, lineRange{start: start + lineDelta, end: seen.end + lineDelta})
		}
	}
	observation.ranges = kept
	if observation.total != 0 {
		observation.total = countLines(after)
	}

	keptBytes := make([]lineRange, 0, len(observation.byteRanges)+1)
	for _, seen := range observation.byteRanges {
		if end := min(seen.end, firstByte); seen.start < end {
			keptBytes = append(keptBytes, lineRange{start: seen.start, end: end})
		}
		if start := max(seen.start, lastByteBefore); start < seen.end {
			keptBytes = append(keptBytes, lineRange{start: start + byteDelta, end: seen.end + byteDelta})
		}
	}
	observation.byteRanges = keptBytes
	if observation.totalBytes != 0 {
		observation.totalBytes = len(after)
	}
	tracker.seen[absPath] = observation
}

func changedLineSpan(before, after string) (firstChanged, lastChangedBefore, delta int) {
	beforeCount := countTrackedLines(before)
	afterCount := countTrackedLines(after)

	prefix := commonLinePrefix(before, after)
	prefix = min(prefix, min(beforeCount, afterCount))
	suffix := commonLineSuffix(before, after, min(beforeCount-prefix, afterCount-prefix))
	return prefix + 1, beforeCount - suffix, afterCount - beforeCount
}

func commonLinePrefix(before, after string) int {
	limit := min(len(before), len(after))
	at := 0
	for at < limit && before[at] == after[at] {
		at++
	}
	lines := strings.Count(before[:at], "\n")
	if lineBoundary(before, at) && lineBoundary(after, at) {
		lines++
	}
	return lines
}

func commonLineSuffix(before, after string, ceiling int) int {
	if ceiling <= 0 {
		return 0
	}
	limit := min(len(before), len(after))
	back := 0
	for back < limit && before[len(before)-1-back] == after[len(after)-1-back] {
		back++
	}
	beforeAt, afterAt := len(before)-back, len(after)-back
	lines := strings.Count(before[beforeAt:], "\n")
	if lineStart(before, beforeAt) && lineStart(after, afterAt) {
		lines++
	}
	return min(lines, ceiling)
}

func lineBoundary(text string, at int) bool { return at == len(text) || text[at] == '\n' }

func lineStart(text string, at int) bool { return at == 0 || text[at-1] == '\n' }

func changedByteSpan(before, after []byte) (firstChanged, lastChangedBefore, delta int) {
	prefix := 0
	for prefix < len(before) && prefix < len(after) && before[prefix] == after[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(before)-prefix && suffix < len(after)-prefix &&
		before[len(before)-1-suffix] == after[len(after)-1-suffix] {
		suffix++
	}
	return prefix, len(before) - suffix, len(after) - len(before)
}

func countLines(content []byte) int {
	if len(content) == 0 {
		return 0
	}
	lines := bytes.Count(content, []byte{'\n'})
	if content[len(content)-1] != '\n' {
		lines++
	}
	return lines
}

func countTrackedLines(text string) int {
	if text == "" {
		return 0
	}
	return strings.Count(text, "\n") + 1
}

func coversFully(ranges []lineRange, start int, end int) bool {
	if start > end {
		return true
	}
	if len(ranges) == 0 {
		return false
	}
	sorted := make([]lineRange, len(ranges))
	copy(sorted, ranges)
	sort.Slice(sorted, func(left int, right int) bool {
		if sorted[left].start != sorted[right].start {
			return sorted[left].start < sorted[right].start
		}
		return sorted[left].end < sorted[right].end
	})
	next := start
	for _, seen := range sorted {
		if seen.start > next {
			return false
		}
		if seen.end >= next {
			next = seen.end + 1
		}
		if next > end {
			return true
		}
	}
	return next > end
}

func coversBytes(ranges []lineRange, start, end int) bool {
	if start >= end {
		return true
	}
	if len(ranges) == 0 {
		return false
	}
	sorted := make([]lineRange, len(ranges))
	copy(sorted, ranges)
	sort.Slice(sorted, func(left, right int) bool {
		if sorted[left].start != sorted[right].start {
			return sorted[left].start < sorted[right].start
		}
		return sorted[left].end < sorted[right].end
	})
	next := start
	for _, seen := range sorted {
		if seen.start > next {
			return false
		}
		if seen.end > next {
			next = seen.end
		}
		if next >= end {
			return true
		}
	}
	return false
}

func (tracker *FileTracker) SeenRange(absPath string, start, end int) bool {
	if tracker == nil {
		return true
	}
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	observation, ok := tracker.seen[absPath]
	if !ok {
		return false
	}
	if observation.whole {
		return true
	}
	return coversFully(observation.ranges, start, end)
}

func (tracker *FileTracker) SeenBytes(absPath string, start, end int) bool {
	if tracker == nil {
		return true
	}
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	observation, ok := tracker.seen[absPath]
	if !ok {
		return false
	}
	return observation.whole || coversBytes(observation.byteRanges, start, end)
}

func (tracker *FileTracker) SeenWhole(absPath string) bool {
	if tracker == nil {
		return true
	}
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	observation, ok := tracker.seen[absPath]
	if !ok {
		return false
	}
	return seenWhole(observation)
}

func seenWhole(observation fileObservation) bool {
	if observation.whole {
		return true
	}
	if observation.total > 0 && coversFully(observation.ranges, 1, observation.total) {
		return true
	}
	return observation.totalBytes > 0 && coversBytes(observation.byteRanges, 0, observation.totalBytes)
}

func (tracker *FileTracker) Version(absPath string) (FileVersion, bool) {
	if tracker == nil {
		return FileVersion{}, false
	}
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	version, ok := tracker.versions[absPath]
	return version, ok
}

func (tracker *FileTracker) RecordCreated(absPath string) {
	if tracker == nil {
		return
	}
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	if tracker.createdSeen == nil {
		tracker.createdSeen = make(map[string]bool)
	}
	if tracker.createdSeen[absPath] {
		return
	}
	tracker.createdSeen[absPath] = true
	tracker.created = append(tracker.created, absPath)
}

func (tracker *FileTracker) CreatedFiles() []string {
	if tracker == nil {
		return nil
	}
	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	out := make([]string, len(tracker.created))
	copy(out, tracker.created)
	return out
}

func (tracker *FileTracker) Forget(absPath string) {
	if tracker == nil {
		return
	}
	tracker.mu.Lock()
	delete(tracker.versions, absPath)
	delete(tracker.seen, absPath)
	tracker.mu.Unlock()
}

func (tracker *FileTracker) CheckConflict(absPath string, currentContent []byte) error {
	if tracker == nil {
		return nil
	}
	version, ok := tracker.Version(absPath)
	if !ok {
		return nil
	}
	if HashContent(currentContent) != version.Hash {
		return ErrFileChangedOnDisk
	}
	return nil
}

func HashContent(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

func fileConflictMessage(relativePath string) string {
	return "Error writing " + relativePath + ": " + ErrFileChangedOnDisk.Error() +
		" (it may have been edited outside QG). Re-read it with read_file, then re-apply your change so you do not overwrite the newer content."
}

func fileUnseenMessage(relativePath string) string {
	return "Error writing " + relativePath + ": the intended change depends on content that has not been read exactly in this session. Read the affected lines with read_file using offset/limit (or byte_offset/byte_limit for a very long line), then retry the edit."
}
