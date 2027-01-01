package audit

import (
	"context"
	"sync"
)

const (
	atOnce       = 6
	maxNoAnswers = 3
	notTried     = "not tried, because the server did not answer for other images"
)

// servers remembers which servers do not answer, so that a dead one does not cost a timeout
// for each of its images.
type servers struct {
	mu        sync.Mutex
	noAnswers map[string]int
}

func (s *servers) dead(address string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.noAnswers[host(address)] >= maxNoAnswers
}

func (s *servers) gaveNoAnswer(address string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.noAnswers == nil {
		s.noAnswers = map[string]int{}
	}
	s.noAnswers[host(address)]++
}

// inParallel calls do for 0 to n-1, a few at once. It returns an error if ctx ended, because
// then some calls were cut short or never made. A panic in a call is raised again here, where
// the caller can recover from it.
func inParallel(ctx context.Context, n int, do func(i int)) error {
	next := make(chan int)
	var workers sync.WaitGroup
	var once sync.Once
	var fault any
	call := func(i int) {
		defer func() {
			if p := recover(); p != nil {
				once.Do(func() { fault = p })
			}
		}()
		do(i)
	}
	for range atOnce {
		workers.Go(func() {
			for i := range next {
				call(i)
			}
		})
	}
	for i := range n {
		if ctx.Err() != nil {
			break
		}
		next <- i
	}
	close(next)
	workers.Wait()
	if fault != nil {
		panic(fault)
	}
	return ctx.Err()
}
