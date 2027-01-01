package ghost

import "testing"

func TestThumbnail(t *testing.T) {
	const site = "https://b.example/content/images/"
	for address, want := range map[string]string{
		site + "2026/10/a.jpg":     site + "size/w600/2026/10/a.jpg",
		site + "2026/10/a.JPEG":    site + "size/w600/2026/10/a.JPEG",
		site + "2026/10/a.png?v=2": site + "size/w600/2026/10/a.png?v=2",
		site + "2026/10/a.webp":    site + "size/w600/2026/10/a.webp",
		"https://storage.ghost.io/c/x/content/images/2026/10/a.jpg": "https://storage.ghost.io/c/x/content/images/size/w600/2026/10/a.jpg",
		// Not certain to be resized, so asked for as they are.
		site + "2026/10/a.svg":                       site + "2026/10/a.svg",
		site + "2026/10/a.gif":                       site + "2026/10/a.gif",
		site + "2026/10/a":                           site + "2026/10/a",
		site + "size/w100/2026/10/a.jpg":             site + "size/w100/2026/10/a.jpg",
		"https://images.example/a.jpg":               "https://images.example/a.jpg",
		"https://x.example/?u=/content/images/a.jpg": "https://x.example/?u=/content/images/a.jpg",
		"": "",
	} {
		if got := Thumbnail(address); got != want {
			t.Errorf("Thumbnail(%q) = %q, want %q", address, got, want)
		}
	}
}
