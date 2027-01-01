package library

import "testing"

func TestFind(t *testing.T) {
	const dir = "https://b.example/content/images/"
	all := []Image{
		{URL: dir + "a/boat.jpg", Original: dir + "a/boat_o.jpg"},
		{URL: dir + "b/boat.jpg"},
		{URL: dir + "b/desk.jpg", Original: dir + "b/desk.jpg"},
	}
	for wanted, n := range map[string]int{
		dir + "a/boat.jpg": 1, dir + "a/boat_o.jpg": 1, "boat_o.jpg": 1,
		"boat.jpg": 2, "desk.jpg": 1, "oat.jpg": 0, "": 0,
	} {
		if got := Find(all, wanted); len(got) != n {
			t.Errorf("%q: got %d images, want %d", wanted, len(got), n)
		}
	}
}
