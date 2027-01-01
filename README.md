# ghost-images

A local image library and audit for [Ghost](https://ghost.org) sites. It finds the images your
posts, pages, tags, authors, newsletters and site settings use, where each one is used, and which
ones need attention: missing alt text, no social card, broken links, images hosted on someone
else's site.

Ghost's Admin API can upload an image but has no endpoint to list them. `ghost-images` rebuilds
the list by reading those places through Ghost's own APIs, so it is meant for Ghost(Pro)
and self-hosted sites alike.

**Status: early, before version 1.0.** [CHANGELOG.md](CHANGELOG.md) lists what each release brings.
Only `apply` and `undo` can change your site, and only if you
[allow it](#changing-your-site). This list shows what exists today.

- [x] Find the images in a post, from its HTML or from the editor's own format (Lexical)
- [x] Read all posts and pages from a site, including feature images and social card images
- [x] Read the images of tags, authors, newsletters and the site itself
- [x] Local index: every image, where it is used, and refreshes that fetch only what changed
- [x] Commands to build the index, list images and find where one is used
- [x] Search by file name, alt text and caption
- [x] Audit: duplicates
- [x] Audit: missing and weak alt text
- [x] Mark images that are only decoration
- [x] Suggest alt text with a model, and review the suggestions
- [x] Audit: social cards
- [x] Audits: broken and external images
- [x] Write accepted alt texts to your site, and take a write back
- [x] Local web app: library, audits and review of alt texts
- [ ] Replace an image

## Install

With [Homebrew](https://brew.sh), on macOS or Linux:

```sh
brew install kevin-burns/tap/ghost-images
```

With [Go](https://go.dev/dl/), on any system:

```sh
go install github.com/kevin-burns/ghost-images@latest
```

Or download the archive for your system, Windows included, from the
[releases page](https://github.com/kevin-burns/ghost-images/releases). The macOS binaries are signed
and notarised by Apple. macOS checks that online the first time you run one.

## Try it

You need a key from Ghost Admin (see [What each key can read](#what-each-key-can-read)).

```sh
export GHOST_IMAGES_URL=https://blog.example
export GHOST_IMAGES_KEY=...        # needed to read your site; see Settings

ghost-images refresh
ghost-images images
ghost-images where-used harbour.jpg
```

`where-used` takes a file name or a full address, and shows each use with its alt text. The blog
in this example is invented:

```text
https://blog.example/content/images/2026/10/harbour.jpg
original: https://blog.example/content/images/2026/10/harbour_o.jpg
  A week on the north coast  feature image  no alt text
  Twelve photos (draft)      in the text    alt: Fishing boats in a small harbour

From 186 posts and pages, read 2027-01-01 16:39.
```

| command | what it does |
|---|---|
| `refresh` | reads the site and updates the local index; `--full` reads every post again |
| `images` | lists the images and how often each is used; `--unused` lists those that nothing uses any more |
| `where-used <image>` | lists every place that uses an image |
| `search <words>` | finds images by file name, alt text and caption |
| `decorative <image>...` | marks images that need no alt text; `--undo` removes the mark, and without an image it lists them |
| `audit alt-text` | lists images with missing or weak alt text, grouped by post |
| `audit social-cards` | lists posts that have no image of their own when shared, or two that do not match |
| `audit broken-images` | asks for every image and lists those that do not load |
| `audit external-images` | lists images that are on someone else's server |
| `audit duplicates` | lists images that were uploaded more than once |
| `suggest` | asks a model for alt text where the audit found it missing or weak |
| `suggestions` | lists the suggested alt texts; `accept`, `reject` and `edit` record your review |
| `plan` | shows what `apply` would change |
| `apply` | writes the accepted alt texts to your site |
| `undo <n>` | takes back one write |
| `history` | lists the writes; `history copy <n>` prints a post as it was before a write |
| `serve` | starts [the web app](#the-web-app) and prints the address to open; `--port <n>` |

Add `--json` to any of them but `serve` for scripts. `history copy` always prints JSON. The exit code is 0 for
success, 1 if the command failed and 2 if the command line was wrong.

## What counts as an image

| in the post | treated as |
|---|---|
| Image and gallery cards, and images inside HTML and Markdown cards | your content: has alt text you can set |
| Header, signup, product, call-to-action, audio and video cards | a card image: listed, but left out of the alt-text audit |
| The icon and thumbnail of a bookmark card | a link preview, taken from the linked page |

Card images are left out of the alt-text audit because Ghost has no field for their alt text. It
writes a fixed value or none, so there is nothing for you to correct.

Ghost serves resized copies of each upload. They are counted as one image, so a photo at four
widths appears once. `data:` images are ignored.

### The original file

The file a post uses is usually not the one you uploaded. By default Ghost
[processes each upload](https://docs.ghost.org/config#image-optimization): at most 2000 pixels
wide, JPEG at 80% quality, metadata removed. It keeps your untouched file beside it, with `_o`
added to the name: `harbour.jpg` and `harbour_o.jpg`.

`refresh` looks for that original once for each image, by asking your site for the file. No key is
sent with these requests. `where-used` shows its address, and `images --json` has it as
`original`: `null` if it could not be checked, and the same as `url` if there is no other file.

The original keeps its metadata, which for a photo can include where it was taken, and anyone who
guesses the `_o` address can download it.

## What each key can read

Create a key in Ghost Admin under **Integrations**, as a custom integration. It gives you a
Content API key and an Admin API key.

| | Content API key | Admin API key |
|---|---|---|
| Published public posts and pages | yes | yes |
| Members-only and paid posts | only what the public sees; reported as not fully read | yes |
| Blocks hidden from the public inside a public post | missing, and Ghost gives no sign of it | yes |
| Drafts | no | yes |
| Images of tags, authors and newsletters, and the site's logo, icon, cover and social cards | of public ones | yes |

With a Content API key, `ghost-images` therefore never calls an image unused. A staff access
token also works in place of an Admin API key, with the permissions of that staff member. What its
role may not read is named in the output, and then no image is called unused either.

How keys are handled:

- An Admin API key is never sent. Each request carries a token signed with it, valid for four
  minutes. Ghost takes a Content API key as part of the request address.
- Keys and tokens are removed from error messages.
- Redirects are refused, so a key cannot follow one to another server. If your site sits behind a
  login gateway, use an address that reaches Ghost directly.
- An Admin API key needs an `https` address, unless the site runs on your own computer.

If the number of posts read does not match the number Ghost reports, the read fails instead of
giving you a list with gaps.

## Settings

Settings are read from the environment.

| variable | what it is |
|---|---|
| `GHOST_IMAGES_URL` | the address of your site |
| `GHOST_IMAGES_KEY` | a Content API key, an Admin API key or a staff access token; needed by `refresh`, `suggest`, `plan`, `apply` and `undo`, and by `serve` to read your site. `plan`, `apply` and `undo` cannot use a Content API key |
| `GHOST_IMAGES_WRITE` | must be `1` for `apply` and `undo` to change your site |
| `GHOST_IMAGES_OLLAMA_URL` | the address of Ollama; `http://127.0.0.1:11434` if not set |
| `MISTRAL_API_KEY` | the key for Mistral models; never stored |

## Search

`search harbour boats` lists the images that have both words, in any mix of file name, alt text and
caption, with every place that uses them. A word also finds longer words that start with it, so
`boat` finds `boats`. Capitals and accents do not matter. It works from the local index.

It searches what is written about an image, not what the image shows. An image with a name such as
`IMG_4032.jpg` and no alt text or caption cannot be found by its subject.

## The alt-text audit

`audit alt-text` checks every place where you can set an alt text: feature images and the images
in your posts. It works from the local index, without an AI model, and reports four problems:

| problem | example |
|---|---|
| no alt text | |
| a file name | `IMG_4032.JPG`, or `harbour-dawn` on `harbour-dawn.jpg` |
| repeats the caption | a screen reader would read the same words twice |
| says nothing | `image`, `Photo 3`, `...` |

It reports only what is certainly not a description, so a short alt text is fine. The list of
words that say nothing is English only.

An empty alt text is right for an image that is only decoration. Ghost has no way to mark one, so
you do it here: `ghost-images decorative divider.png`. The audit then accepts that image without an
alt text everywhere it is used, and says how many places it left out. If it has an alt text that is
a file name or says nothing, that is still reported, because a screen reader would read it out.

Finding problems is not a failure: the exit code is still 0, and
scripts can count `findings` in the `--json` output.

## Suggesting alt text

`suggest` asks a model for an alt text in each place that `audit alt-text` reports. It works from
the index, so run `refresh` first. It also reads those posts from your site again, so it needs
`GHOST_IMAGES_KEY`.

```sh
ollama pull glm-5.3-flash:cloud
ghost-images suggest --model ollama/glm-5.3-flash:cloud --limit 5
ghost-images suggestions
```

`suggest` changes nothing on your site. Suggestions are kept in the local index. A model can be wrong, so
read each suggestion and compare it with the image before you accept it.

### Choosing a model

There is no default. Give one as `--model provider/name`. It is remembered for the site, so later
runs can leave `--model` out. The providers that work now are `ollama`, for local and cloud models,
and `mistral`. An Ollama model must already be on your Ollama server, and must be able to look at
images.

| model | where it runs |
|---|---|
| `ollama/glm-5.3-flash:cloud` | recommended; Ollama's cloud |
| `mistral/zai-glm-5-3-flash` | recommended; Mistral |
| `ollama/gemma4:12b-mlx` | recommended to keep everything on your own computer; an MLX build, for Macs |

### What is sent, and to whom

The model gets, for each place:

- the image file that the post uses, which for an upload is usually Ghost's processed copy, not
  your original;
- the post title, whether it is the feature image or in the text, and the caption;
- for an image in the text, the nearest heading above it and the passages just before and after it;
- for a feature image, the first passage of the post.

It goes to the model you chose: Mistral, Ollama's cloud, or your Ollama server. An Ollama cloud
model sends it off your computer, even though you reach it through a local address. The same is
true of an Ollama server on another machine. In these cases `suggest` names the receiver before the
first question, and does not wait for you to confirm.

Posts and pages that are not published, such as drafts, are left out unless you add `--drafts`.
With it, their images and text are sent too. Each post is read again at the start of a run, so one
that you have unpublished since the last refresh is left out as well. Published posts for members
only are not drafts: if your key can read them, they are sent.

### Runs

`--limit <n>` asks about at most `n` places. A place that has a suggestion is not asked again,
whether the suggestion is open, accepted or rejected. A place that got none is tried again on the
next run. If a post has changed since the last refresh so that its image or alt text no longer
matches, run `refresh` first. A run stops when the model fails three times in a row. A file that
cannot be described, such as an SVG, does not count towards that.

### Reviewing

```sh
ghost-images suggestions                          # list them, each with a number
ghost-images suggestions accept 1 2
ghost-images suggestions reject 3
ghost-images suggestions edit 4 "your own text"   # accepts your text instead
```

An accepted suggestion is only recorded as accepted until you [`apply`](#changing-your-site) it.
Your own text passes the same checks as a
model's: at most 191 characters, which is Ghost's limit for a feature image, not a copy of the
caption, and not a file name or a word that says nothing. The list shows only places that the audit
still reports, so one that you have since fixed on the site drops out after a `refresh`.

## The social card audit

When someone shares a post, Ghost offers one image for Facebook and most other apps, and one for
X. Each uses the image you set for it, then the feature image, then a site-wide image. It never
uses the other card's image. `audit social-cards` reports two cases:

- **No image of its own:** the post is shared with the site-wide image, the same as every other
  such post, or with none.
- **The cards differ and only one was set:** the other fell back to a feature image that is a
  different picture. If you set both, the audit takes the difference to be on purpose.

Posts that use their feature image for both cards are counted but not reported, because that works.

## Broken and external images

`audit broken-images` asks for each image once, at the address your posts use, and sorts the ones
that do not load into two lists:

- **Broken:** the server says there is no such image, sends a web page in its place, or no longer
  exists.
- **Could not be checked:** the server refused, failed or did not answer. A reader may still see
  the image, so look at it yourself. If your own computer is offline, every image ends up here.

It sends no key, but each server that holds one of your images sees a request from your computer.

`audit external-images` lists the images your site uses that are on a server you do not control,
where they can change or disappear without notice. It works from the local index and asks nobody.
An author photo that Ghost took from Gravatar and the cover image that comes with Ghost are on other
servers too, so they are listed.
Pictures in link previews are left out, because the linked page chose them.

Pictures chosen with Ghost's Unsplash picker are listed too. Ghost does not copy them: the post
links to the file on Unsplash's server.

Ghost(Pro) keeps uploads on a server of its own, which many blogs share. So the place that holds
most of your uploads is counted as yours, and uploads of another blog on that server are listed.

## Duplicates

`audit duplicates` reports two kinds:

- **Same file:** the originals have the same SHA-256 hash, so they are identical. This is one picture uploaded twice.
- **Same name:** two different files that share a name, such as `boats.jpg` from two months. This is
  only a hint, so compare them yourself. Ghost adds `-1` to a name that is taken, so `boats-1.jpg`
  counts as the same name when there is a `boats.jpg`. Names such as `image.png` are ignored.

A picture that was resized or saved again is a different file, and is found only if it kept its
name. Images used only in link previews are left out.

It asks your site, and any other server that holds your images, for the size of each file, and
downloads only those of equal size. Nothing is changed or deleted.

## The local index

What was read is kept in one SQLite file on your computer. The file is not sent anywhere;
[`suggest`](#suggesting-alt-text) sends images and post text to the model you choose.
The file holds the titles of your drafts, so on macOS and Linux it is created readable only by you.
Each site has its own file, in `~/.local/share/ghost-images` (or under `XDG_DATA_HOME` if you set
it), and in `%LOCALAPPDATA%\ghost-images` on Windows. Your decorative marks, the suggestions with
your review of them, and the chosen model are kept there too, and no refresh removes them. Deleting
the file loses them, and with them the history of writes, which holds a copy of each post from before
each write. A copy has the full text of the post, also of a draft. Everything else in the file can be read again
from Ghost.

A refresh asks Ghost for the id and time of every post and page, fetches the ones whose time
changed, and removes the ones that are gone. Tags, authors and newsletters work the same way. The
site settings have no time, so they are read each time. If anything fails on the way, the index stays as it
was. Looking for original files comes last, and one that cannot be checked is tried again at the
next refresh. Switching between a Content API key and an Admin API key reads everything again, because
the two see different things.

Know these limits:

- **"Unused" means that no post, page, tag, author, newsletter or site setting uses it.** Theme files
  and theme settings, code injection, snippets, and emails that are not posts, such as welcome
  emails, are not read. Check those before you delete anything.
- **Only images the index has seen in use can be found unused.** Ghost does not list uploads,
  so an image that was already unused before the first refresh stays unknown.
- A draft with no text can change without its time changing. A full refresh picks that up.

## Changing your site

`apply` writes the alt texts that you have accepted. It changes alt text and nothing else. No other
command writes to your site, except `undo`.

```sh
ghost-images plan                 # show what would change
GHOST_IMAGES_WRITE=1 ghost-images apply   # show it again, ask, then write
ghost-images history
GHOST_IMAGES_WRITE=1 ghost-images undo 1    # take back write 1
```

Set like this, the permission lasts for one command only.

Writing needs two things: `GHOST_IMAGES_WRITE=1`, and your answer. `apply` and `undo` ask before
they write, and only a `y` or `yes` counts. `--yes` skips the question, and `--json` needs it. Both
commands need an Admin API key or a staff access token.

### What is planned

`plan` reads each post from your site as it is now. It changes nothing and does not need
`GHOST_IMAGES_WRITE`. It shows each new alt text, and what is left out and why:

- A post that has changed since the last refresh is left out. Run `refresh` first.
- An image with a weak alt text keeps it, unless you add `--replace`.
- An image can be in a post twice. If the new texts could not be told apart to take them back, one
  use is left out.

An image used twice in a post with the same old text gets the same new text in both places. The plan
says "(2 places)", and each place counts as one alt text.

### HTML and Markdown cards

In these cards the alt text is part of text that you wrote. `plan` and `apply` warn about each
image with an accepted text that is in such a card, and leave the card alone. With `--cards` they
change its alt text too, and nothing else in the card. An image whose alt text cannot be safely told
apart from the text around it is still left out.

A Markdown image (`![text](address)`) cannot take every text, because Ghost would drop or reformat
some characters. A text with any of these is left out, and the plan says so:

- `\` `` ` `` `*` `[` `]` `~` `^` `|` `<`, or a line break
- `==`
- `_` that is not inside a word
- `&` that starts an entity, such as `&amp;` or `&#42;`

Change the text with `suggestions edit`, or change the image in Ghost's editor.

### What happens on a write

`apply` reads each post again just before writing it. If it has changed since the plan, it is left
out. A copy of the post is kept on your computer first. Then all changes to the post are sent in one
request, and the answer is checked. A write that goes wrong stops the run. Ctrl-C at the question
changes nothing, and during a run it stops between posts. The command says what was written, what was
left out, what was not reached and where the outcome is not known. An outcome is not known after a
timeout or a server error, unless the new texts are on the site. Then it refreshes the local
index; after Ctrl-C, run `refresh` yourself.

Ghost's own protection does not cover the alt text of a feature image: on Ghost 6.85, a change to it
with an out-of-date timestamp was accepted. So an edit in Ghost's editor in the moment between the
last read and the write can be missed for a feature image. The kept copy is the way back.

### Taking a write back

`undo <n>` takes back one write; `history` shows the numbers. It puts the old alt texts back where
the new ones are still there. An alt text that someone has changed since is left as it is. Other
edits to the post stay.

The text comes back, but not always byte for byte. A missing alt text comes back as an empty one. In
a card, its quotes or escapes may be written differently. An old text that a Markdown image cannot
take is not put back; the kept copy has it.

`undo` may change HTML and Markdown cards only if the write could, so `--cards` is not needed. An
undo is a write too, with a copy and a number of its own. The suggestions that it takes back are
open for review again. If you undo an undo, the suggestions stay as they are, and the first write
can be undone again.

If an undo takes back only some of a write, `history` says "partly undone", and you can run it again
for the rest.

## The web app

```sh
ghost-images serve
```

It starts a web app on your computer and prints its address. Open that address in your browser: in
most terminals you can hold Cmd (on a Mac) or Ctrl and click it, or you can copy and paste it. Keep
the terminal window open while you use the app.

The app uses the same settings and the same local index as the commands. It cannot change your site;
`plan`, `apply` and `undo` stay in the terminal. Ctrl-C ends it. Use `--port <n>` for a fixed port.

The app is light or dark, as your computer is set. The switch at the top right changes that, and is
remembered for the site.

| page | what is there |
|---|---|
| Library | every image, 60 to a page, with alt-text problems circled; search; filters for images that need attention, unused ones and decorative ones; a refresh button |
| One image | the picture, its address and original, where it is used, its suggestions, and the decorative mark |
| Audits | the five audits; broken images and duplicates run when you press their Check button, because they ask other servers |
| Review alt text | one suggestion at a time next to its picture: accept, edit, reject, skip or go back, also with the keys A, R, S and B, and E to edit, which you can turn off; and a list of all suggestions |
| Get suggestions | choose a model, see how many places will be asked about and who receives the images, then start |

A refresh, a check or a run of suggestions goes on in the background, one at a time, also if you
close the browser. A run of suggestions shows how far it is, the file it is at, the failures and,
after a few images, about how long is left. You can stop it, and review while it goes on. Every
suggestion is kept as it arrives, so the next run goes on from there. The result of a check is
kept only until the program ends.

The unused filter means what `images --unused` means: nothing that `ghost-images` reads uses them, among the
images the index has seen. [The local index](#the-local-index) says what is not read.

Your browser loads the pictures from where your posts have them, so those servers see requests
from your computer. For an upload the library asks for Ghost's copy 600 pixels wide.

### Who can reach it

- It listens on `127.0.0.1` only, and answers only to that exact address.
- The address it prints holds a random code, made new at each launch, and every page of the app is
  under it. A request without that code is refused. Do not share the address. The code is visible
  in your browser history, and it stops working when the app stops.
- Changes to the local index are refused if they come from another website.
- No API key is sent to the browser.

It is plain HTTP, which never leaves your computer.

## Development

You need the Go version in [go.mod](go.mod), and [golangci-lint](https://golangci-lint.run) for
`make lint`.

```sh
make build              # writes ./ghost-images
make test               # unit tests; they never call a live site
make lint
make precommit-install  # install the git hooks
```

Lint and security suppressions (`//nolint`, `#nosec`) are refused by a hook and in CI: fix the
code instead. The `private-terms` and `strategy-terms` hooks read word lists that are not in this
repository, so they fail on any other clone. Skip them with
`SKIP=private-terms,strategy-terms git commit`.

Design decisions, the Ghost behaviour they rest on, and the package layout are in
[docs/DESIGN.md](docs/DESIGN.md), and the steps of a release in [docs/RELEASING.md](docs/RELEASING.md).
To report a vulnerability, see [SECURITY.md](SECURITY.md).

## Licence

[MIT](LICENSE)
