package library

import "path"

// Find returns every image that wanted can mean: the address of an image or of its original, or
// the file name of either. An address must be that of an upload, not of a resized copy.
func Find(all []Image, wanted string) []Image {
	var found []Image
	for _, i := range all {
		if wanted != "" && (wanted == i.URL || wanted == i.Original || wanted == path.Base(i.URL) || wanted == path.Base(i.Original)) {
			found = append(found, i)
		}
	}
	return found
}
