package credstore

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func fileStore(t *testing.T, dir string) *Store {
	t.Helper()
	store, err := New(Options{Dir: dir, Storage: "file"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return store
}

func TestConcurrentSetKeepsEveryKey(t *testing.T) {
	dir := t.TempDir()
	store := fileStore(t, dir)

	const n = 100
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if err := store.Set(fmt.Sprintf("p%03d", i), fmt.Sprintf("k%03d", i)); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("Set: %v", err)
	}

	got, err := store.Providers()
	if err != nil {
		t.Fatalf("Providers: %v", err)
	}
	if len(got) != n {
		t.Fatalf("kept %d of %d concurrent writes", len(got), n)
	}
	for i := 0; i < n; i++ {
		key, ok, err := store.Get(fmt.Sprintf("p%03d", i))
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if !ok || key != fmt.Sprintf("k%03d", i) {
			t.Fatalf("p%03d = %q (present=%v); a writer's own value must survive", i, key, ok)
		}
	}
}

func TestADeleteCannotClobberAConcurrentSet(t *testing.T) {
	dir := t.TempDir()
	store := fileStore(t, dir)

	const churn = 40
	for i := 0; i < churn; i++ {
		if err := store.Set(fmt.Sprintf("churn%02d", i), "v"); err != nil {
			t.Fatal(err)
		}
	}

	const adds = 60
	var wg sync.WaitGroup
	for i := 0; i < adds; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_ = store.Set(fmt.Sprintf("added%02d", i), "v")
		}(i)
	}
	for i := 0; i < churn; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, _ = store.Delete(fmt.Sprintf("churn%02d", i))
		}(i)
	}
	wg.Wait()

	got, err := store.Providers()
	if err != nil {
		t.Fatal(err)
	}
	survivors := map[string]bool{}
	for _, name := range got {
		survivors[name] = true
	}
	missing := []string{}
	for i := 0; i < adds; i++ {
		name := fmt.Sprintf("added%02d", i)
		if !survivors[name] {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		t.Fatalf("%d of %d concurrent Set calls were clobbered by a racing Delete: %v",
			len(missing), adds, missing)
	}
	for i := 0; i < churn; i++ {
		if survivors[fmt.Sprintf("churn%02d", i)] {
			t.Fatalf("churn%02d survived; the deletes did nothing and this test proves nothing", i)
		}
	}
}

func TestConcurrentSetAcrossProcesses(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns processes")
	}
	helper := os.Getenv("QG_CREDSTORE_HELPER_DIR")
	if helper != "" {
		store, err := New(Options{Dir: helper, Storage: "file"})
		if err != nil {
			os.Exit(3)
		}
		prefix := os.Getenv("QG_CREDSTORE_HELPER_PREFIX")
		for i := 0; i < 25; i++ {
			if err := store.Set(fmt.Sprintf("%s%02d", prefix, i), "v"); err != nil {
				os.Exit(4)
			}
		}
		os.Exit(0)
	}

	dir := t.TempDir()
	const children = 4
	var wg sync.WaitGroup
	failures := make(chan string, children)
	for c := 0; c < children; c++ {
		wg.Add(1)
		go func(c int) {
			defer wg.Done()
			cmd := exec.Command(os.Args[0], "-test.run=TestConcurrentSetAcrossProcesses", "-test.v")
			cmd.Env = append(os.Environ(),
				"QG_CREDSTORE_HELPER_DIR="+dir,
				fmt.Sprintf("QG_CREDSTORE_HELPER_PREFIX=c%d_", c),
			)
			if out, err := cmd.CombinedOutput(); err != nil {
				failures <- fmt.Sprintf("child %d: %v\n%s", c, err, out)
			}
		}(c)
	}
	wg.Wait()
	close(failures)
	for failure := range failures {
		t.Fatal(failure)
	}

	store := fileStore(t, dir)
	got, err := store.Providers()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != children*25 {
		t.Fatalf("kept %d of %d keys written by %d concurrent processes", len(got), children*25, children)
	}
}

func TestTheLockIsNotTheDataFile(t *testing.T) {
	dir := t.TempDir()
	store := fileStore(t, dir)
	if store.lockPath() == store.file {
		t.Fatal("the lock is the data file; rename would carry it away")
	}
	if !strings.HasPrefix(filepath.Base(store.lockPath()), filepath.Base(store.file)) {
		t.Fatalf("lock %q is not beside the data file %q", store.lockPath(), store.file)
	}
	if err := store.Set("p", "k"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(store.lockPath()); err != nil {
		t.Fatalf("the lock file was not created: %v", err)
	}
	if err := store.Set("q", "k"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(store.lockPath()); err != nil {
		t.Fatalf("the lock file did not survive a write: %v", err)
	}
}

func TestOperationsFailWhenTheLockCannotBeAcquired(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "creds")
	store := fileStore(t, dir)
	if err := os.WriteFile(dir, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := store.Set("openai", "sk-test"); err == nil {
		t.Error("Set reported success although the lock could not be acquired")
	}
	if _, err := store.Delete("openai"); err == nil {
		t.Error("Delete reported success although the lock could not be acquired")
	}
	if _, _, err := store.Get("openai"); err == nil {
		t.Error("Get reported success although the lock could not be acquired")
	}
	if _, err := store.Providers(); err == nil {
		t.Error("Providers reported success although the lock could not be acquired")
	}
	if raw, err := os.ReadFile(dir); err != nil || string(raw) != "not a directory" {
		t.Errorf("the blocking file was modified: %q (err %v)", raw, err)
	}
}
