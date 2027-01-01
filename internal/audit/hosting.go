package audit

import (
	"context"
	"net/url"
	"strings"
	"sync"

	"github.com/kevin-burns/ghost-images/internal/library"
)

// ImageFinding is an image that needs attention, with every place that uses it.
type ImageFinding struct {
	URL string
	// Detail is the reason, or for an external image the server it is on.
	Detail string
	Uses   []library.Placement
}

// ExternalReport is the outcome of External.
type ExternalReport struct {
	Checked int
	Images  []ImageFinding
}

// External finds images that are on a server the site does not control. Link previews are left
// out, because the linked page chose them.
//
// A hosted site can keep its uploads on a server shared with other sites, and nothing says
// which part of it is its own. storageOf returns the storage an upload is in, or "" if the
// address is not an upload. The storage that holds the most images is taken to be the site's.
func External(uses []library.Placement, storageOf func(imageURL string) string) ExternalReport {
	var chosen []library.Placement
	sites := map[string]bool{}
	for _, p := range uses {
		if h := host(p.Document.URL); h != "" {
			sites[h] = true
		}
		if p.Use.Role != library.RoleLinkPreview {
			chosen = append(chosen, p)
		}
	}
	images := byImage(chosen)
	storage := mainStorage(images, sites, storageOf)
	r := ExternalReport{Checked: len(images)}
	for _, i := range images {
		h := host(i.URL)
		if h == "" || sites[h] || (storage != "" && storageOf(i.URL) == storage) {
			continue
		}
		i.Detail = h
		r.Images = append(r.Images, i)
	}
	return r
}

// mainStorage returns the storage on another server that holds the most images, or "" if the
// site itself holds at least as many.
func mainStorage(images []ImageFinding, sites map[string]bool, storageOf func(string) string) string {
	counts := map[string]int{}
	onSite, best := 0, ""
	for _, i := range images {
		s := storageOf(i.URL)
		if s == "" {
			continue
		}
		if sites[host(i.URL)] {
			onSite++
			continue
		}
		counts[s]++
	}
	for _, i := range images { // in order of use, so that a tie always ends the same way
		if s := storageOf(i.URL); counts[s] > max(onSite, counts[best]) {
			best = s
		}
	}
	return best
}

// host is the server name without port and www.
func host(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
}

// byImage groups uses by image, in order of first use.
func byImage(uses []library.Placement) []ImageFinding {
	var images []ImageFinding
	at := map[string]int{}
	for _, p := range uses {
		i, ok := at[p.Use.URL]
		if !ok {
			i = len(images)
			at[p.Use.URL] = i
			images = append(images, ImageFinding{URL: p.Use.URL})
		}
		images[i].Uses = append(images[i].Uses, p)
	}
	return images
}

// State is what happened when an image was asked for.
type State int

const (
	// Unclear means the server answered, but not in a way that says whether a reader sees it.
	Unclear State = iota
	// Loads means a reader sees the image.
	Loads
	// Gone means the server says there is no image at the address.
	Gone
	// NoSuchServer means the server's name does not exist, or this computer is offline.
	NoSuchServer
	// NoAnswer means the server could not be reached.
	NoAnswer
)

// Checker asks for an image as a reader's browser would. The detail says why it does not load.
type Checker interface {
	Check(ctx context.Context, imageURL string) (state State, detail string)
}

// BrokenReport is the outcome of Broken. Unknown images are not known to be broken.
type BrokenReport struct {
	Checked         int
	Broken, Unknown []ImageFinding
}

const (
	checksAtOnce  = 6
	maxNoAnswers  = 3
	serverSkipped = "not tried, because the server did not answer for other images"
)

// Broken asks for every image once and reports those that do not load.
func Broken(ctx context.Context, c Checker, uses []library.Placement) (BrokenReport, error) {
	images := byImage(uses)
	states := make([]State, len(images))
	var (
		mu        sync.Mutex
		noAnswers = map[string]int{}
		wg        sync.WaitGroup
	)
	next := make(chan int)
	for range checksAtOnce {
		wg.Go(func() {
			for i := range next {
				server := host(images[i].URL)
				mu.Lock()
				skip := noAnswers[server] >= maxNoAnswers
				mu.Unlock()
				if skip {
					states[i], images[i].Detail = NoAnswer, serverSkipped
					continue
				}
				states[i], images[i].Detail = c.Check(ctx, images[i].URL)
				if states[i] == NoAnswer {
					mu.Lock()
					noAnswers[server]++
					mu.Unlock()
				}
			}
		})
	}
	for i := range images {
		if ctx.Err() != nil {
			break
		}
		next <- i
	}
	close(next)
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return BrokenReport{}, err // what was cut short would look like a finding
	}

	online := false
	for _, s := range states {
		online = online || s == Loads
	}
	r := BrokenReport{Checked: len(images)}
	for i, image := range images {
		switch s := states[i]; {
		case s == Loads:
		case s == Gone, s == NoSuchServer && online:
			r.Broken = append(r.Broken, image)
		default:
			r.Unknown = append(r.Unknown, image)
		}
	}
	return r, nil
}
