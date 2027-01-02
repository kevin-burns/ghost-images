# Changelog

What changed for people who use Altsheet. The notes of each release are its section here.

## [0.3.0]

- **Writes accepted alt texts from the web app.** Start it with `altsheet serve --write`. The new Changes page
  shows each picture with its old and new text, and what is left out and why. It asks before a run, and writes
  nothing if the plan has changed by then. You can stop a run between two posts.
- The new History page lists every write, with the copy of the post from before. With `--write`, you can undo a
  write there.
- A refresh with a Content API key no longer stops with "got 13 of 17" on a site where Ghost counts tags that
  it does not send.

## [0.2.0]

- **ghost-images is now Altsheet.** The command is `altsheet` and the settings begin with `ALTSHEET_`. The
  old names of the settings still work, and an index from 0.1.0 is used where it is, with your accepted
  texts and the history of your writes. Ghost's trademark policy asks other products not to have "Ghost" in
  their name.
- Suggests alt text with models of OpenAI, Google Gemini and Anthropic too, with your own API key.
- Reads the images of tags, authors, newsletters and the site settings too, so they are no longer listed
  as unused, and the audits for broken, external and duplicate images include them. After the update,
  `images --unused` asks for one `refresh` first. An index that this version has opened cannot be opened by 0.1.0.
- `version` and the foot of each page in the web app say which commit a build was made from and where
  its source code is.

## [0.1.0]

The first release, under the name ghost-images.

- **Library:** reads the posts and pages of a Ghost site and keeps a local index of every image, where
  it is used and its alt text. A refresh reads only what has changed.
- **Search** by file name, alt text and caption.
- **Audits:** missing and weak alt text, social cards, broken images, images on other servers, and
  duplicates.
- **Alt-text suggestions** from a model that you choose: Ollama, on your own computer or in its cloud,
  or Mistral. You review each text before it is used.
- **Changing your site:** `plan` shows what would change, `apply` writes the alt texts you accepted, and
  `undo` takes a write back. Both need `GHOST_IMAGES_WRITE=1` and your answer, and keep a copy of each
  post first. Nothing else on your site is changed.
- **Web app:** `serve` gives you the library, the audits and the review in your browser, on your
  computer only. It cannot change your site.

Known limits:

- Images of tags, authors, the site itself and the theme are not read, so an image that is listed as
  unused can still be one of those.
- Tested with Ghost 6.85. Ghost(Pro) has not been tried.
