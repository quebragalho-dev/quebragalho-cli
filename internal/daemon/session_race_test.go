package daemon

import (
	"sync"
	"testing"
)

func TestSessionLineRaceWithCancelAndFinish(t *testing.T) {
	for iter := 0; iter < 30; iter++ {
		sess := newSession("s", "", 0)
		sess.Started()

		stop := make(chan struct{})
		var pump sync.WaitGroup
		pump.Add(1)
		go func() {
			defer pump.Done()
			for {
				select {
				case <-stop:
					return
				default:
					sess.Line("x")
				}
			}
		}()

		var drainers sync.WaitGroup
		for i := 0; i < 150; i++ {
			_, live, cancel := sess.Subscribe()
			drainers.Add(1)
			go func() {
				defer drainers.Done()
				for range live {
				}
			}()
			cancel()
		}

		sess.finish(0, nil)
		close(stop)
		pump.Wait()
		drainers.Wait()
	}
}
