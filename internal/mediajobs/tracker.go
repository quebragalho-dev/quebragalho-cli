package mediajobs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quebragalho-dev/quebragalho-cli/internal/pathjail"
	"github.com/quebragalho-dev/quebragalho-cli/internal/tools"
)

type Gateway interface {
	VideoStatus(ctx context.Context, id string) (status string, progress int, err error)
	DownloadVideo(ctx context.Context, id string, w io.Writer) (int64, error)
	CancelVideo(ctx context.Context, id string) error
}

type PermanentError struct {
	Err error
}

func (e *PermanentError) Error() string {
	if e == nil || e.Err == nil {
		return "mediajobs: erro definitivo do gateway"
	}
	return e.Err.Error()
}

func (e *PermanentError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

var ErrJobAlreadyReady = errors.New("mediajobs: vídeo já pronto e sendo baixado")

type CancelFailure struct {
	JobID string
	Err   error
}

type CancelReport struct {
	Cancelled   []string
	Downloading []string
	Failed      []CancelFailure
}

type EventKind string

const (
	EventCreated   EventKind = "created"
	EventProgress  EventKind = "progress"
	EventCompleted EventKind = "completed"
	EventFailed    EventKind = "failed"
	EventCancelled EventKind = "cancelled"
)

type Event struct {
	JobID    string
	Kind     EventKind
	Progress int
	Path     string
	AbsPath  string
	Model    string
	Display  string
	CostBRL  string
	Message  string
}

type Snapshot struct {
	JobID    string
	Model    string
	Display  string
	Progress int
	Status   string
}

type job struct {
	id          string
	model       string
	display     string
	prompt      string
	seconds     int
	resolution  string
	costBRL     string
	status      string
	progress    int
	lastProgEv  int
	lastGood    time.Time
	downloading bool
	canceling   bool
	done        bool
	cancel      context.CancelFunc
	tempPath    string
	partialPath string
}

type Tracker struct {
	gateway     Gateway
	root        string
	interval    time.Duration
	giveUpAfter time.Duration
	wg          sync.WaitGroup

	mu     sync.Mutex
	jobs   map[string]*job
	notify func(Event)
	closed bool
	cancel context.CancelFunc
	ctx    context.Context
}

const (
	defaultPollInterval = 5 * time.Second
	defaultGiveUpAfter  = 5 * time.Minute
	closeWaitCap        = 2 * time.Second
	saveAttempts        = 100
)

func New(gateway Gateway, workspaceRoot string) *Tracker {
	ctx, cancel := context.WithCancel(context.Background())
	return &Tracker{
		gateway:     gateway,
		root:        strings.TrimSpace(workspaceRoot),
		interval:    defaultPollInterval,
		giveUpAfter: defaultGiveUpAfter,
		jobs:        map[string]*job{},
		ctx:         ctx,
		cancel:      cancel,
	}
}

func (t *Tracker) SetNotify(notify func(Event)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.notify = notify
}

func (t *Tracker) SetGiveUpAfter(d time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if d > 0 {
		t.giveUpAfter = d
	}
}

func (t *Tracker) Downloading() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, entry := range t.jobs {
		if !entry.done && entry.downloading {
			return true
		}
	}
	return false
}

func (t *Tracker) SetPollInterval(d time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if d > 0 {
		t.interval = d
	}
}

func (t *Tracker) emit(event Event) {
	t.mu.Lock()
	notify := t.notify
	t.mu.Unlock()
	if notify != nil {
		notify(event)
	}
}

func (t *Tracker) eventFor(entry *job, kind EventKind, message string) Event {
	return Event{
		JobID:    entry.id,
		Kind:     kind,
		Progress: entry.progress,
		Model:    entry.model,
		Display:  entry.display,
		CostBRL:  entry.costBRL,
		Message:  message,
	}
}

func (t *Tracker) TrackVideo(jobID, model, display, prompt string, seconds int, resolution, costBRL string) error {
	if strings.TrimSpace(jobID) == "" {
		return errors.New("mediajobs: job id vazio")
	}
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return errors.New("mediajobs: rastreador encerrado")
	}
	if _, dup := t.jobs[jobID]; dup {
		t.mu.Unlock()
		return fmt.Errorf("mediajobs: job %q já acompanhado", jobID)
	}
	ctx, cancel := context.WithCancel(t.ctx)
	entry := &job{
		id:         jobID,
		model:      strings.TrimSpace(model),
		display:    strings.TrimSpace(display),
		prompt:     prompt,
		seconds:    seconds,
		resolution: strings.TrimSpace(resolution),
		costBRL:    strings.TrimSpace(costBRL),
		status:     "queued",
		lastProgEv: -1,
		lastGood:   time.Now(),
		cancel:     cancel,
	}
	t.jobs[jobID] = entry
	t.wg.Add(1)
	t.mu.Unlock()

	t.emit(t.eventFor(entry, EventCreated, ""))
	go func() {
		defer t.wg.Done()
		t.poll(ctx, jobID)
	}()
	return nil
}

func (t *Tracker) Active() []Snapshot {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]Snapshot, 0, len(t.jobs))
	for _, entry := range t.jobs {
		if entry.done {
			continue
		}
		out = append(out, Snapshot{
			JobID:    entry.id,
			Model:    entry.model,
			Display:  entry.display,
			Progress: entry.progress,
			Status:   entry.status,
		})
	}
	return out
}

func (t *Tracker) Cancel(ctx context.Context, id string) error {
	t.mu.Lock()
	entry, ok := t.jobs[id]
	if !ok || entry.done {
		t.mu.Unlock()
		if !ok {
			return fmt.Errorf("mediajobs: job %q desconhecido", id)
		}
		return nil
	}
	if entry.downloading {
		t.mu.Unlock()
		return fmt.Errorf("%w (job %s)", ErrJobAlreadyReady, id)
	}
	t.mu.Unlock()

	status, _, err := t.gateway.VideoStatus(ctx, id)
	if err != nil {
		var permanent *PermanentError
		if errors.As(err, &permanent) {
			t.finishWith(id, EventFailed, fmt.Sprintf("O gateway recusou o vídeo (job %s): %v. Nada foi cobrado; a reserva voltou ao saldo.", id, err))
			return nil
		}
		return fmt.Errorf("mediajobs: não foi possível confirmar o estado do vídeo (job %s): %v; o vídeo segue sendo acompanhado", id, err)
	}
	normalized := strings.ToLower(strings.TrimSpace(status))
	if normalized == "completed" {
		if t.beginDownload(id) {
			go t.runDownload(id)
		}
		return fmt.Errorf("%w (job %s)", ErrJobAlreadyReady, id)
	}
	switch normalized {
	case "failed":
		t.finishWith(id, EventFailed, fmt.Sprintf("O gateway não conseguiu gerar o vídeo (job %s). Nada foi cobrado; a reserva voltou ao saldo.", id))
		return fmt.Errorf("mediajobs: o vídeo (job %s) já havia falhado", id)
	case "expired":
		t.finishWith(id, EventFailed, fmt.Sprintf("O vídeo expirou no gateway antes do download (job %s). Nada foi cobrado; a reserva voltou ao saldo.", id))
		return fmt.Errorf("mediajobs: o vídeo (job %s) já havia expirado", id)
	case "cancelled":
		t.finishWith(id, EventCancelled, fmt.Sprintf("Geração do vídeo cancelada (job %s); a reserva foi devolvida.", id))
		return fmt.Errorf("mediajobs: o vídeo (job %s) já estava cancelado", id)
	}
	if normalized != "queued" && normalized != "running" {
		return fmt.Errorf("mediajobs: não foi possível confirmar um estado cancelável para o vídeo (job %s, estado %q); o vídeo segue sendo acompanhado", id, normalized)
	}

	t.mu.Lock()
	entry, ok = t.jobs[id]
	if !ok || entry.done {
		t.mu.Unlock()
		return nil
	}
	if entry.downloading {
		t.mu.Unlock()
		return fmt.Errorf("%w (job %s)", ErrJobAlreadyReady, id)
	}
	entry.canceling = true
	t.mu.Unlock()

	err = t.gateway.CancelVideo(ctx, id)
	if err != nil {
		t.mu.Lock()
		if current, ok := t.jobs[id]; ok && !current.done {
			current.canceling = false
		}
		t.mu.Unlock()
		return err
	}
	t.mu.Lock()
	entry, ok = t.jobs[id]
	if !ok || entry.done {
		t.mu.Unlock()
		return nil
	}
	if entry.downloading {
		entry.canceling = false
		t.mu.Unlock()
		return fmt.Errorf("%w (job %s)", ErrJobAlreadyReady, id)
	}
	entry.done = true
	cancel := entry.cancel
	delete(t.jobs, id)
	t.mu.Unlock()

	cancel()
	t.emit(t.eventFor(entry, EventCancelled, fmt.Sprintf("Geração do vídeo cancelada (job %s); a reserva foi devolvida.", id)))
	return nil
}

func (t *Tracker) CancelAll(ctx context.Context) CancelReport {
	t.mu.Lock()
	ids := make([]string, 0, len(t.jobs))
	for id, entry := range t.jobs {
		if entry.done {
			continue
		}
		if entry.downloading {
			ids = append(ids, id)
			continue
		}
		ids = append(ids, id)
	}
	t.mu.Unlock()
	var report CancelReport
	for _, id := range ids {
		t.mu.Lock()
		entry, ok := t.jobs[id]
		downloading := ok && !entry.done && entry.downloading
		t.mu.Unlock()
		if !ok {
			continue
		}
		if downloading {
			report.Downloading = append(report.Downloading, id)
			continue
		}
		err := t.Cancel(ctx, id)
		switch {
		case err == nil:
			report.Cancelled = append(report.Cancelled, id)
		case errors.Is(err, ErrJobAlreadyReady):
			report.Downloading = append(report.Downloading, id)
		default:
			report.Failed = append(report.Failed, CancelFailure{JobID: id, Err: err})
		}
	}
	return report
}

// Close stops every polling goroutine without touching the gateway.
// The owner of each in-flight download (its own goroutine) closes and
// removes its temp and partial on cancellation; Close waits for that
// (capped so quit never hangs on a stuck gateway) and then sweeps whatever
// is still recorded, in best effort. Windows cannot delete open files,
// which is why the sweep never races the owner: removal of an open file
// happens only on the owning goroutine, after close.
func (t *Tracker) Close() {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.closed = true
	t.cancel()
	t.mu.Unlock()
	done := make(chan struct{})
	go func() {
		t.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(closeWaitCap):
	}
	t.mu.Lock()
	type leftovers struct {
		temp    string
		partial string
	}
	var pending []leftovers
	for _, entry := range t.jobs {
		if entry.tempPath != "" || entry.partialPath != "" {
			pending = append(pending, leftovers{temp: entry.tempPath, partial: entry.partialPath})
		}
	}
	t.mu.Unlock()
	for _, item := range pending {
		if item.temp != "" {
			_ = os.Remove(item.temp)
		}
		if item.partial != "" {
			if root, err := os.OpenRoot(t.root); err == nil {
				_ = root.Remove(item.partial)
				_ = root.Close()
			}
		}
	}
}

func (t *Tracker) intervalOf() time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.interval
}

func (t *Tracker) poll(ctx context.Context, id string) {
	ticker := time.NewTicker(t.intervalOf())
	defer ticker.Stop()
	if !t.pollOnce(ctx, id) {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.ctx.Done():
			return
		case <-ticker.C:
			if !t.pollOnce(ctx, id) {
				return
			}
		}
	}
}

func (t *Tracker) pollOnce(ctx context.Context, id string) bool {
	t.mu.Lock()
	entry, ok := t.jobs[id]
	if !ok || entry.done {
		t.mu.Unlock()
		return false
	}
	if entry.canceling {
		t.mu.Unlock()
		return true
	}
	t.mu.Unlock()

	status, progress, err := t.gateway.VideoStatus(ctx, id)
	if err != nil {
		return t.noteFailure(ctx, id, err)
	}
	return t.applyStatus(id, status, progress)
}

func (t *Tracker) noteFailure(ctx context.Context, id string, err error) bool {
	var permanent *PermanentError
	isPermanent := errors.As(err, &permanent)
	t.mu.Lock()
	entry, ok := t.jobs[id]
	if !ok || entry.done {
		t.mu.Unlock()
		return false
	}
	if entry.canceling {
		t.mu.Unlock()
		return true
	}
	patient := time.Since(entry.lastGood) < t.giveUpAfter
	t.mu.Unlock()
	if isPermanent {
		t.finishWith(id, EventFailed, fmt.Sprintf("O gateway recusou o vídeo (job %s): %v. Nada foi cobrado; a reserva voltou ao saldo.", id, err))
		return false
	}
	if patient {
		return true
	}
	cancelErr := t.gateway.CancelVideo(ctx, id)
	t.mu.Lock()
	if current, ok := t.jobs[id]; ok && !current.done {
		current.done = true
		entry = current
	} else {
		t.mu.Unlock()
		return false
	}
	delete(t.jobs, id)
	t.mu.Unlock()
	if cancelErr != nil {
		t.emit(t.eventFor(entry, EventFailed, fmt.Sprintf("Não foi possível acompanhar o vídeo (job %s): sem resposta do gateway. O cancelamento de melhor esforço falhou (%v); o vídeo pode ainda ser gerado e cobrado.", id, cancelErr)))
	} else {
		t.emit(t.eventFor(entry, EventFailed, fmt.Sprintf("Não foi possível acompanhar o vídeo (job %s): sem resposta do gateway. Enviei um cancelamento de melhor esforço; se ele não passou, o vídeo pode ainda ser gerado e cobrado.", id)))
	}
	return false
}

func (t *Tracker) applyStatus(id, status string, progress int) bool {
	normalized := strings.ToLower(strings.TrimSpace(status))
	t.mu.Lock()
	entry, ok := t.jobs[id]
	if !ok || entry.done {
		t.mu.Unlock()
		return false
	}
	if entry.canceling {
		t.mu.Unlock()
		return true
	}
	entry.lastGood = time.Now()
	entry.status = normalized
	if clamped := clampProgress(progress); clamped != entry.progress {
		entry.progress = clamped
	}
	changed := entry.progress != entry.lastProgEv
	if changed {
		entry.lastProgEv = entry.progress
	}
	t.mu.Unlock()

	switch normalized {
	case "completed":
		t.finishCompleted(id)
		return false
	case "failed":
		t.finishWith(id, EventFailed, fmt.Sprintf("O gateway não conseguiu gerar o vídeo (job %s). Nada foi cobrado; a reserva voltou ao saldo.", id))
		return false
	case "expired":
		t.finishWith(id, EventFailed, fmt.Sprintf("O vídeo expirou no gateway antes do download (job %s). Nada foi cobrado; a reserva voltou ao saldo.", id))
		return false
	case "cancelled":
		t.finishWith(id, EventCancelled, fmt.Sprintf("Geração do vídeo cancelada (job %s); a reserva foi devolvida.", id))
		return false
	default:
	}
	if changed {
		t.mu.Lock()
		snapshot := *entry
		t.mu.Unlock()
		t.emit(t.eventFor(&snapshot, EventProgress, ""))
	}
	return true
}

func clampProgress(progress int) int {
	if progress < 0 {
		return 0
	}
	if progress > 100 {
		return 100
	}
	return progress
}

func (t *Tracker) finishWith(id string, kind EventKind, message string) {
	t.mu.Lock()
	entry, ok := t.jobs[id]
	if !ok {
		t.mu.Unlock()
		return
	}
	entry.done = true
	delete(t.jobs, id)
	t.mu.Unlock()
	t.emit(t.eventFor(entry, kind, message))
}

func (t *Tracker) beginDownload(id string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	entry, ok := t.jobs[id]
	if !ok || entry.done || entry.downloading || t.closed {
		return false
	}
	entry.downloading = true
	entry.status = "downloading"
	entry.progress = 100
	t.wg.Add(1)
	return true
}

func (t *Tracker) finishCompleted(id string) {
	if !t.beginDownload(id) {
		return
	}
	t.runDownload(id)
}

func (t *Tracker) runDownload(id string) {
	defer t.wg.Done()
	file, err := t.downloadIntoTemp(id)
	if err != nil {
		t.finishWith(id, EventFailed, fmt.Sprintf("O vídeo foi gerado e cobrado, mas o download falhou (job %s): %v. Tente de novo mais tarde.", id, err))
		return
	}
	rel, abs, err := t.saveMP4(id, file)
	_ = os.Remove(file)
	if err != nil {
		t.finishWith(id, EventFailed, fmt.Sprintf("O vídeo foi gerado e cobrado, mas não foi salvo (job %s): %v.", id, err))
		return
	}
	t.mu.Lock()
	entry, ok := t.jobs[id]
	if ok && !entry.done {
		entry.done = true
		entry.progress = 100
	}
	if !ok {
		t.mu.Unlock()
		_ = os.Remove(abs)
		return
	}
	delete(t.jobs, id)
	t.mu.Unlock()
	completed := t.eventFor(entry, EventCompleted, "")
	completed.Path = rel
	completed.AbsPath = abs
	completed.Progress = 100
	t.emit(completed)
}

func (t *Tracker) downloadIntoTemp(id string) (string, error) {
	if strings.TrimSpace(t.root) == "" {
		return "", errors.New("pasta de trabalho indisponível")
	}
	staging, err := os.CreateTemp("", "qg-video-*.mp4")
	if err != nil {
		return "", fmt.Errorf("não foi possível preparar o download: %v", err)
	}
	path := staging.Name()
	t.setTempPath(id, path)
	_, downloadErr := t.gateway.DownloadVideo(t.ctx, id, staging)
	closeErr := staging.Close()
	if downloadErr != nil {
		_ = os.Remove(path)
		t.setTempPath(id, "")
		return "", downloadErr
	}
	if closeErr != nil {
		_ = os.Remove(path)
		t.setTempPath(id, "")
		return "", fmt.Errorf("não foi possível fechar o download: %v", closeErr)
	}
	return path, nil
}

func (t *Tracker) saveMP4(id, staged string) (string, string, error) {
	src, err := os.Open(staged)
	if err != nil {
		return "", "", fmt.Errorf("não foi possível ler o download: %v", err)
	}
	defer func() { _ = src.Close() }()
	if info, err := src.Stat(); err != nil {
		return "", "", fmt.Errorf("não foi possível ler o download: %v", err)
	} else if info.Size() == 0 {
		return "", "", errors.New("o gateway devolveu o vídeo vazio")
	}
	root, err := os.OpenRoot(t.root)
	if err != nil {
		return "", "", fmt.Errorf("não foi possível abrir a pasta de trabalho: %v", err)
	}
	defer func() { _ = root.Close() }()
	stem := time.Now().Format("2006-01-02") + "-" + tools.MediaFileSlug(t.promptOf(id))
	for attempt := 0; attempt < saveAttempts; attempt++ {
		name := stem + ".mp4"
		if attempt > 0 {
			name = stem + "-" + itoa(attempt+1) + ".mp4"
		}
		rel := filepath.Join("qg-media", name)
		file, cleaned, err := pathjail.CreateFileExclusive(root, rel)
		if err != nil {
			if errors.Is(err, fs.ErrExist) {
				continue
			}
			return "", "", fmt.Errorf("não foi possível reservar o arquivo: %v", err)
		}
		t.setPartialPath(id, cleaned)
		if _, err := io.Copy(file, &ctxReader{ctx: t.ctx, r: src}); err != nil {
			_ = file.Close()
			_ = root.Remove(cleaned)
			t.setPartialPath(id, "")
			return "", "", fmt.Errorf("falha ao salvar o arquivo: %v", err)
		}
		if err := file.Close(); err != nil {
			_ = root.Remove(cleaned)
			t.setPartialPath(id, "")
			return "", "", fmt.Errorf("falha ao salvar o arquivo: %v", err)
		}
		t.setPartialPath(id, "")
		return cleaned, filepath.Join(t.root, cleaned), nil
	}
	return "", "", errors.New("não há nome livre em qg-media para salvar")
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxReader) Read(p []byte) (int, error) {
	select {
	case <-c.ctx.Done():
		return 0, c.ctx.Err()
	default:
	}
	return c.r.Read(p)
}

func (t *Tracker) setTempPath(id, path string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if entry, ok := t.jobs[id]; ok && !entry.done {
		entry.tempPath = path
	}
}

func (t *Tracker) setPartialPath(id, cleaned string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if entry, ok := t.jobs[id]; ok && !entry.done {
		entry.partialPath = cleaned
	}
}

func (t *Tracker) promptOf(id string) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if entry, ok := t.jobs[id]; ok {
		return entry.prompt
	}
	return ""
}

func itoa(number int) string {
	return strconv.Itoa(number)
}
