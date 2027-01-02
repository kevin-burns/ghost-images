# Altsheet

![Altsheet, the contact sheet for your Ghost blog: the images on your site, where each one is used, and which ones need attention. On the right, a contact sheet of nine drawn pictures. Two have a red circle, with the labels "No alt" and "File name".](docs/img/social-preview.png)

**The contact sheet for your Ghost blog: every image, where you use it, and which ones need attention.**

Altsheet is a local image library and audit for [Ghost](https://ghost.org)® sites. It finds the
images that your site uses, and shows where each one is used. It reads posts, pages, tags, authors,
newsletters and the site settings.

It also shows which images need attention:

- images with missing or weak alt text
- posts without their own image for social cards
- images that do not load
- images on the server of someone else

The Admin API of Ghost can upload an image, but it cannot list the images. Altsheet makes the list
from the content that it reads through Ghost's own APIs. It is meant for Ghost(Pro) and for
self-hosted sites.

**Status: early, before version 1.0.** [CHANGELOG.md](CHANGELOG.md) lists what each release brings.
Only `apply`, `undo` and the web app can change your site, and only if you
[allow it](#changing-your-site). This list shows the features that exist today.

- [x] Find the images in a post, from its HTML or from the editor's own format (Lexical)
- [x] Read all posts and pages from a site, including feature images and social card images
- [x] Read the images of tags, authors, newsletters and the site itself
- [x] Local index: every image, where it is used, and refreshes that get only the changes
- [x] Commands to build the index, list images and find where one is used
- [x] Search by file name, alt text and caption
- [x] Audit: duplicates
- [x] Audit: missing and weak alt text
- [x] Mark images that are only decoration
- [x] Suggest alt text with a model, and review the suggestions
- [x] Audit: social cards
- [x] Audits: broken and external images
- [x] Write accepted alt texts to your site, and undo a write
- [x] Local web app: library, audits and review of alt texts
- [x] Write accepted alt texts from the web app, and undo a write there
- [ ] Replace an image

## Install

With [Homebrew](https://brew.sh), on macOS or Linux:

```sh
brew install kevin-burns/tap/altsheet
```

With [Go](https://go.dev/dl/), on any system:

```sh
go install github.com/kevin-burns/altsheet@latest
```

You can also download the archive for your system from the
[releases page](https://github.com/kevin-burns/altsheet/releases). There are archives for macOS, Linux
and Windows. The macOS binaries are signed, and Apple notarised them. macOS checks this online when you
run one for the first time.

### If you used ghost-images

Altsheet had the name `ghost-images` in version 0.1.0. Install Altsheet, then use the command `altsheet`.

If you installed `ghost-images` with Homebrew, upgrade it. Homebrew can refuse to load a cask with a new
name until you trust it, so trust it first:

```sh
brew update
brew trust --cask kevin-burns/tap/altsheet
brew upgrade --cask altsheet
```

- Altsheet continues to use the index that you have, in its old folder. It keeps your accepted texts and
  the history of your writes.
- Settings with the old names, such as `GHOST_IMAGES_URL`, continue to work. If you set both names,
  Altsheet uses the new one.

## Try it

1. Create a key in Ghost Admin. See [What each key can read](#what-each-key-can-read).
2. Set the address of your site and the key. See [Settings](#settings).
3. Read your site with `refresh`.
4. Ask about your images.

```sh
export ALTSHEET_URL=https://blog.example
export ALTSHEET_KEY=...        # keep this key secret

altsheet refresh
altsheet images
altsheet where-used harbour.jpg
```

`where-used` accepts a file name or a full address. It shows each use with its alt text. The blog in this
example is not a real one:

```text
https://blog.example/content/images/2026/10/harbour.jpg
original: https://blog.example/content/images/2026/10/harbour_o.jpg
  A week on the north coast  feature image  no alt text
  Twelve photos (draft)      in the text    alt: Fishing boats in a small harbour

From 186 posts and pages, read 2027-01-01 16:39.
```

| command | what it does |
|---|---|
| `refresh` | reads the site and updates the local index. `--full` reads every post again |
| `images` | lists the images and how often each is used. `--unused` lists the images that nothing uses now |
| `where-used <image>` | lists every place that uses an image |
| `search <words>` | finds images by file name, alt text and caption |
| `decorative <image>...` | marks images that need no alt text. `--undo` removes the mark. Without an image, the command lists the marked images |
| `audit alt-text` | lists images with missing or weak alt text, grouped by post |
| `audit social-cards` | lists posts that have no image of their own when someone shares them, or two images that do not match |
| `audit broken-images` | asks for every image and lists the images that do not load |
| `audit external-images` | lists images on a server that is not yours |
| `audit duplicates` | lists images that you uploaded more than once |
| `suggest` | asks a model for alt text where the audit found it missing or weak |
| `suggestions` | lists the suggested alt texts. `accept`, `reject` and `edit` record your review |
| `plan` | shows what `apply` would change |
| `apply` | writes the accepted alt texts to your site |
| `undo <n>` | puts the old alt texts of one write back |
| `history` | lists the writes. `history copy <n>` prints a post as it was before a write |
| `serve` | starts [the web app](#the-web-app) and prints the address to open. `--port <n>` sets the port. `--write` [allows writing](#write-from-the-web-app) |

For scripts, add `--json` to any command except `serve`. `history copy` always prints JSON.

| exit code | meaning |
|---|---|
| 0 | success |
| 1 | the command failed |
| 2 | the command line was wrong |

## What counts as an image

| in the post | how Altsheet sees it |
|---|---|
| Image and gallery cards, and images inside HTML and Markdown cards | your content. You can set the alt text |
| Header, signup, product, call-to-action, audio and video cards | a card image. The lists show it, but the alt-text audit does not check it |
| The icon and thumbnail of a bookmark card | a link preview. It comes from the linked page |

The alt-text audit does not check card images, because Ghost has no field for their alt text. Ghost
writes a fixed value or no value, so you cannot correct it.

Ghost serves resized copies of each upload. Altsheet counts them as one image, so a photo at four
widths appears once. It ignores `data:` images.

### The original file

The file that a post uses is usually not the file that you uploaded. By default, Ghost
[processes each upload](https://docs.ghost.org/config#image-optimization). The processed file is at most
2000 pixels wide, has a JPEG quality of 80% and has no metadata. Ghost keeps your original file next to
it, with `_o` added to the name: `harbour.jpg` and `harbour_o.jpg`.

`refresh` looks for the original of each image once. To do this, it asks your site for the file. It sends
no key with these requests. `where-used` shows the address of the original. `images --json` shows it as
`original`. The value is `null` if the check was not possible. It is the same as `url` if there is no
other file.

**Privacy:** the original keeps its metadata. For a photo, this can include the place where you took it.
Anyone who guesses the `_o` address can download the file.

## What each key can read

In Ghost Admin, open **Integrations** and add a custom integration. It gives you a Content API key and an
Admin API key.

| | Content API key | Admin API key |
|---|---|---|
| Published public posts and pages | yes | yes |
| Members-only and paid posts | only what the public sees. The output says that they are not fully read | yes |
| Blocks hidden from the public inside a public post | no, and Ghost does not show that they are missing | yes |
| Drafts | no | yes |
| Images of tags, authors and newsletters, and the site's logo, icon, cover and social cards | only public ones | yes |

For this reason, Altsheet never calls an image unused when you use a Content API key.

You can also use a staff access token in place of an Admin API key. It has the permissions of that staff
member. If the role may not read something, the output names it. Then Altsheet also calls no image
unused.

How Altsheet handles keys:

- It never sends an Admin API key. Each request has a token that the key signed. The token is valid for
  four minutes.
- It sends a Content API key as part of the request address, because Ghost requires this.
- It removes keys and tokens from error messages.
- It refuses redirects, so that a key cannot go to another server. If your site is behind a login gateway,
  use an address that reaches Ghost directly.
- An Admin API key needs an `https` address, unless the site runs on your own computer.

If the number of posts does not match the number that Ghost reports, the read fails. You do not get a
list with gaps.

## Settings

Altsheet reads its settings from the environment.

| variable | what it is |
|---|---|
| `ALTSHEET_URL` | the address of your site |
| `ALTSHEET_KEY` | a Content API key, an Admin API key or a staff access token. `refresh`, `suggest`, `plan`, `apply` and `undo` need it, and `serve` needs it to read your site. `plan`, `apply` and `undo` cannot use a Content API key |
| `ALTSHEET_WRITE` | must be `1` for `apply` and `undo` to change your site. The web app does not use it: see [Write from the web app](#write-from-the-web-app) |
| `ALTSHEET_OLLAMA_URL` | the address of Ollama. The default is `http://127.0.0.1:11434` |
| `MISTRAL_API_KEY` | the key for Mistral models |
| `OPENAI_API_KEY` | the key for OpenAI models |
| `GEMINI_API_KEY` | the key for Google Gemini models |
| `ANTHROPIC_API_KEY` | the key for Anthropic models |

You need a model key only for the provider that you use. Altsheet never stores a key.

## Search

`search harbour boats` lists the images that have both words, and every place that uses them. The words can
be in the file name, the alt text or the caption, in any mix. A word also finds longer words that start
with it, so `boat` finds `boats`. Capitals and accents do not matter. The search uses the local index.

The search looks at the words about an image, not at the picture. It cannot find `IMG_4032.jpg` by its
subject if the image has no alt text and no caption.

## The alt-text audit

`audit alt-text` checks every place where you can set an alt text: feature images and the images in your
posts. It uses the local index and no AI model. It reports four problems:

| problem | example |
|---|---|
| no alt text | |
| a file name | `IMG_4032.JPG`, or `harbour-dawn` on `harbour-dawn.jpg` |
| repeats the caption | a screen reader would read the same words twice |
| says nothing | `image`, `Photo 3`, `...` |

The audit reports only a text that is certainly not a description, so a short alt text is fine. The list
of words that say nothing is English only.

### Decorative images

An empty alt text is correct for an image that is only decoration. Ghost has no mark for such an image, so
you mark it here:

```sh
altsheet decorative divider.png
```

The audit then accepts this image without an alt text in every place, and says how many places it left
out. It still reports an alt text that is a file name or says nothing, because a screen reader would read
it aloud.

The exit code is 0 also when the audit finds problems. Scripts can count `findings` in the `--json`
output.

## Suggesting alt text

`suggest` asks a model for an alt text in each place that `audit alt-text` reports. It uses the index, so
run `refresh` first. It also reads those posts from your site again, so it needs `ALTSHEET_KEY`.

```sh
ollama pull glm-5.3-flash:cloud
altsheet suggest --model ollama/glm-5.3-flash:cloud --limit 5
altsheet suggestions
```

`suggest` changes nothing on your site. It keeps the suggestions in the local index. A model can be wrong.
Read each suggestion and compare it with the image before you accept it.

### Choosing a model

There is no default model. Give one with `--model provider/name`. Altsheet remembers it for the site,
so you can leave out `--model` in later runs.

| provider | what it needs |
|---|---|
| `ollama` | an Ollama server that has the model. The model runs on that server or in Ollama's cloud |
| `mistral` | `MISTRAL_API_KEY` |
| `openai` | `OPENAI_API_KEY` |
| `gemini` | `GEMINI_API_KEY` |
| `anthropic` | `ANTHROPIC_API_KEY` |

The model must accept images. A small, cheap model is enough, because an alt text needs no complex reasoning.
`suggest` asks each model for the least reasoning that it offers. If a model of a provider with a key refuses
that setting, `suggest` tries the next one, and last the default of the model.

Each provider sets its own prices. Use `--limit` for a first test.

These models gave good answers in our tests:

| model | notes |
|---|---|
| `ollama/glm-5.3-flash:cloud` | recommended. Ollama's cloud |
| `mistral/zai-glm-5-3-flash` | recommended. Mistral |
| `openai/gpt-6-luna` | tested with one image only. OpenAI |
| `gemini/gemini-3.5-flash-lite` | tested with one image only. Google |
| `anthropic/claude-haiku-5-5` | tested with one image only. Anthropic |
| `ollama/gemma4:12b-mlx` | recommended to keep everything on your own computer. An MLX build, for Macs |

### What is sent, and to whom

For each place, the model gets:

- the image file that the post uses. For an upload, this is usually the copy that Ghost processed, not your
  original
- the post title and the caption
- whether the image is the feature image or is in the text
- for an image in the text, the nearest heading above it and the passages just before and after it
- for a feature image, the first passage of the post

The data goes to the provider of the model that you chose: Mistral, OpenAI, Google, Anthropic, Ollama's cloud or
your Ollama server. An Ollama cloud model sends the data off your computer, although you reach it through a local address. An Ollama server on
another computer also gets the data. In these cases, `suggest` names the receiver before the first
question. It does not wait for you to confirm.

**Free use of Gemini:** Google can use what you send to improve its products, and people can read it. This does
not apply to paid use, or to use in the European Economic Area, Switzerland and the United Kingdom. See
[Google's terms](https://ai.google.dev/gemini-api/terms).

Altsheet asks OpenAI and Google not to store the request for later use. Each provider has its own rules
for how long it keeps data, for example to find abuse.

`suggest` leaves out posts and pages that are not published, such as drafts. With `--drafts`, it sends
their images and text too. It reads each post again at the start of a run. So it also leaves out a post
that you unpublished after the last refresh.

Published posts for members only are not drafts. If your key can read them, `suggest` sends them.

### Runs

`--limit <n>` asks about at most `n` places. `suggest` does not ask again about a place that has an open,
accepted or rejected suggestion. If a place got no suggestion, the next run tries it again.

If a post changed after the last refresh, its image or alt text may no longer match. Then run `refresh`
first.

A run stops when the model fails three times in a row. A file that the model cannot describe, such as an
SVG, does not count as a failure.

### Reviewing

```sh
altsheet suggestions                          # list them, each with a number
altsheet suggestions accept 1 2
altsheet suggestions reject 3
altsheet suggestions edit 4 "your own text"   # accepts your text instead
```

Altsheet only records that you accepted a suggestion. To write it to your site, use
[`apply`](#changing-your-site).

Your own text must pass the same checks as the text of a model:

- It has at most 191 characters, which is Ghost's limit for a feature image.
- It is not a copy of the caption.
- It is not a file name or a word that says nothing.

The list shows only the places that the audit still reports. If you corrected an alt text on the site, it
leaves the list after a `refresh`.

## The social card audit

When someone shares a post, Ghost offers one image for Facebook and most other apps, and one image for X.
Each card uses the first of these that exists:

1. the image that you set for the card
2. the feature image
3. the image for the whole site

A card never uses the image of the other card. `audit social-cards` reports two cases:

- **No image of its own:** the post has the image for the whole site, the same as every other such post, or
  no image.
- **The cards differ and you set only one:** the other card uses a feature image that is a different
  picture. If you set both, the audit assumes that the difference is on purpose.

The audit counts posts that use their feature image for both cards, but does not report them, because that
works.

## Broken and external images

### Broken images

`audit broken-images` asks for each image once, at the address that your site uses. It puts the images that do
not load in two lists:

- **Broken:** the server says that there is no such image, or sends a web page in its place. An image is
  also broken if its server no longer exists.
- **Could not be checked:** the server refused, failed or did not answer. A reader may still see the image,
  so look at it yourself. If your own computer is offline, every image is in this list.

The audit sends no key. Each server that holds one of your images sees a request from your computer.

### External images

`audit external-images` lists the images on a server that you do not control. There they can change or
disappear without notice. The audit uses the local index and sends no requests.

The list also includes:

- an author photo that Ghost got from Gravatar
- the cover image that comes with Ghost
- a picture from Ghost's Unsplash picker. Ghost does not copy it. The post links to the file on Unsplash's
  server

The audit leaves out pictures in link previews, because the linked page chose them.

Ghost(Pro) keeps uploads on its own server, which many blogs share. So the audit counts the place that holds
most of your uploads as yours. It lists uploads of another blog on that server.

## Duplicates

`audit duplicates` reports two kinds:

- **Same file:** the originals have the same SHA-256 hash, so they are identical. You uploaded one picture
  twice.
- **Same name:** two different files have the same name, such as `boats.jpg` from two months. This is only
  a hint, so compare them yourself. Ghost adds `-1` to a name that exists, so `boats-1.jpg` counts as the
  same name when there is a `boats.jpg`. The audit ignores names such as `image.png`.

If you resized a picture or saved it again, it is a different file. The audit finds it only if it kept its
name. The audit leaves out images that only link previews use.

The audit asks your site, and any other server that holds your images, for the size of each file. It
downloads only files of equal size. It changes and deletes nothing.

## The local index

Altsheet keeps what it read in one SQLite file on your computer. It sends the file nowhere. But
[`suggest`](#suggesting-alt-text) sends images and post text to the model that you choose.

Each site has its own file:

| system | folder |
|---|---|
| macOS and Linux | `~/.local/share/altsheet`, or `altsheet` in `XDG_DATA_HOME` if you set it |
| Windows | `%LOCALAPPDATA%\altsheet` |

The file holds the titles of your drafts. On macOS and Linux, only you can read the file.

**Do not delete the file if you want to keep your work.** It also holds these items, and Ghost does not have
them:

- your decorative marks
- the suggestions and your review of them
- the model that you chose
- the history of writes, with a copy of each post from before each write. A copy has the full text of the
  post, also of a draft

No refresh removes these items. Altsheet can read everything else from Ghost again.

### What a refresh does

1. It asks Ghost for the id and the time of every post, page, tag, author and newsletter.
2. It gets those with a changed time, and removes those that no longer exist. The site settings have no time,
   so it reads them each time.
3. It looks for original files. If a check fails, the next refresh tries again.

If step 1 or 2 fails, the index stays as it was. If you change between a Content API key and an Admin API
key, `refresh` reads everything again, because the two keys see different things.

### Limits

- **"Unused" means that no post, page, tag, author, newsletter or site setting uses the image.**
  Altsheet does not read theme files, theme settings, code injection or snippets. It also does not
  read emails that are not posts, such as welcome emails. Check all of these before you delete an image.
- **Altsheet can call an image unused only if it saw the image in use before.** Ghost does not list
  uploads. So an image that was unused before the first refresh stays unknown.
- A draft without text can change although its time does not change. Use `refresh --full` to find such a
  change.

## Changing your site

`apply` writes the alt texts that you accepted. It changes alt text and nothing else. Except `undo` and
the [web app](#write-from-the-web-app), nothing else in Altsheet writes to your site.

```sh
altsheet plan                      # show what would change
ALTSHEET_WRITE=1 altsheet apply    # show it again, ask, then write
altsheet history
ALTSHEET_WRITE=1 altsheet undo 1   # put the old texts of write 1 back
```

In these examples, the permission is valid for one command only.

A write needs two things: `ALTSHEET_WRITE=1` and your answer. `apply` and `undo` ask before they write.
They continue only if you answer `y` or `yes`. `--yes` skips the question, and `--json` needs `--yes`. Both
commands need an Admin API key or a staff access token.

### What the plan shows

`plan` reads each post from your site as it is now. It changes nothing and does not need
`ALTSHEET_WRITE`. It shows each new alt text. It also shows what it leaves out, and why:

- It leaves out a post that changed after the last refresh. Run `refresh` first.
- It keeps a weak alt text, unless you add `--replace`.
- An image can be in a post twice. If `undo` could not tell the new texts apart, the plan leaves out one of
  the two uses.

If an image is in a post twice with the same old text, both places get the same new text. The plan then
says "(2 places)". Each place counts as one alt text.

### HTML and Markdown cards

In these cards, the alt text is part of text that you wrote. `plan` and `apply` warn about each image in such
a card that has an accepted text. They do not change the card.

With `--cards`, they also change the alt text in the card, and nothing else in it. They still leave out an
image if they cannot safely tell its alt text apart from the text around it.

A Markdown image (`![text](address)`) cannot have every text, because Ghost would drop or reformat some
characters. The plan leaves out a text with any of these, and says so:

- `\` `` ` `` `*` `[` `]` `~` `^` `|` `<`, or a line break
- `==`
- `_` that is not inside a word
- `&` that starts an entity, such as `&amp;` or `&#42;`

Change the text with `suggestions edit`, or change the image in Ghost's editor.

### What happens during a write

For each post, `apply` does these steps:

1. It reads the post again. If the post changed after the plan, `apply` leaves it out.
2. It keeps a copy of the post on your computer.
3. It sends all changes to the post in one request.
4. It checks the answer. If a write fails, the run stops.

Then `apply` refreshes the local index.

**To stop:** press Ctrl-C. At the question, this changes nothing. During a run, it stops between two posts.
After Ctrl-C, run `refresh` yourself.

At the end, `apply` says what it wrote, what it left out and what it did not reach. It also names each post
with an unknown result. A result is unknown after a timeout or a server error, unless the new texts are on
the site.

**Do not edit a post in Ghost while `apply` writes to it.** Ghost's own protection does not cover the alt text
of a feature image. Ghost 6.85 accepted such a change with an out-of-date time. So `apply` can miss an edit
that you make between its last read and its write. You can get the old post from the copy.

### Undo a write

`undo <n>` puts the old alt texts of one write back. `history` shows the numbers. If someone changed an alt
text after the write, `undo` does not touch it. Other edits to the post stay.

The old text comes back, but sometimes not byte for byte:

- A missing alt text comes back as an empty alt text.
- In a card, the quotes or escapes can be different.
- `undo` does not put back an old text that a Markdown image cannot have. The copy has it.

`undo` may change HTML and Markdown cards only if the write could, so it does not need `--cards`.

An undo is also a write, with its own copy and its own number. Its suggestions are open for review again. You
can undo an undo. Then the suggestions stay as they are, and you can undo the first write again.

If an undo puts back only some of the texts, `history` says "partly undone". You can run it again for the
rest.

## The web app

```sh
altsheet serve
```

1. Run the command. It starts a web app on your computer and prints an address.
2. Open the address in your browser. In most terminals, hold Cmd (on a Mac) or Ctrl and click the address.
   You can also copy it.
3. Keep the terminal window open while you use the app.
4. To stop the app, press Ctrl-C in the terminal.

Use `--port <n>` for a fixed port.

The app uses the same settings and the same local index as the commands. It cannot change your site, unless
you [allow it](#write-from-the-web-app).

The app is light or dark, as you set your computer. The switch at the top right changes this. The app
remembers your choice for the site.

| page | what is there |
|---|---|
| Library | every image, 60 to a page, with a circle around alt-text problems. Search. Filters for images that need attention, unused images and decorative images. A refresh button |
| One image | the picture, its address and original, where it is used, its suggestions, and the decorative mark |
| Audits | the five audits. Broken images and duplicates start when you press their Check button, because they ask other servers |
| Review alt text | one suggestion at a time next to its picture, and a list of all suggestions. You can accept (A), edit (E), reject (R), skip (S) or go back (B). You can turn the keys off |
| Changes | what the accepted texts would change, each with its picture, and what is left out and why |
| History | every write to your site, its result, and the copy of the post from before |
| Get suggestions | choose a model, see the number of places and who receives the images, then start |

The app does a refresh, a check or a run of suggestions in the background, one at a time. The work continues
if you close the browser.

A run of suggestions shows its progress, the current file and the failures. After a few images, it also
shows about how much time is left. You can stop the run, and you can review while it continues. The app keeps
every suggestion when it arrives, so the next run continues from there. It keeps the result of a check only
until the program ends.

The "Unused" filter shows the same images as `images --unused`. See [Limits](#limits) for what
Altsheet does not read.

### Write from the web app

```sh
altsheet serve --write
```

This needs an Admin API key or a staff access token. A band at the top of each page says that writing is
allowed. The permission ends when you stop the app. Without `--write`, the app shows the changes but has no
button that writes, and you cannot allow writing in the browser.

1. Accept alt texts on the Review page.
2. Open **Changes**. The app reads the posts from your site and shows the old and the new text of each image.
3. Press **Write**. The next page shows how many alt texts go to how many posts.
4. Press **Write** again to start.

The app leaves out the same alt texts as `plan`. Two buttons on the page include more for the next run:
**Replace weak alt texts too** is the same as `--replace`, and **Change alt texts in cards too** is the same as
`--cards`.

If the plan is different when you confirm it, the app writes nothing and shows the new plan. During a run it does
the same steps as [`apply`](#what-happens-during-a-write).

**To stop a run:** press **Stop**. The app finishes the current post, then it stops. If you press Ctrl-C in the
terminal during a run, the program also finishes the current post before it ends. This can take some minutes if your
site does not answer. Then refresh the library when you start the app again.

**To undo a write:** open **History** and press **Undo**. The app shows what goes back before it writes.

### Where the pictures come from

Your browser loads the pictures from the servers that hold them. So those servers see requests from your
computer. For an upload, the library asks for Ghost's copy with a width of 600 pixels.

### Who can reach it

- The app listens on `127.0.0.1` only, and answers only to that exact address.
- **Do not share the address that it prints.** The address has a random code, and the app refuses a request
  without that code. Your browser history shows the code. Each start makes a new code, and the old one stops
  working.
- The app refuses a change to the local index that comes from another website.
- The app sends no API key to the browser.

The app uses plain HTTP. This traffic never leaves your computer.

## Development

You need the Go version in [go.mod](go.mod). For `make lint`, you also need
[golangci-lint](https://golangci-lint.run).

```sh
make build              # writes ./altsheet
make test               # run the tests, which never call a live site
make lint
make precommit-install  # install the git hooks
```

A hook and CI refuse lint and security suppressions (`//nolint`, `#nosec`). Correct the code instead.

The `private-terms` and `strategy-terms` hooks read word lists that are not in this repository. So they fail on
any other clone. Skip them with `SKIP=private-terms,strategy-terms git commit`.

To report a vulnerability, see [SECURITY.md](SECURITY.md).

## Licence

[MIT](LICENSE)

## Trademark

Altsheet is an independent project. It is not affiliated with Ghost Foundation.

Ghost is a trademark of Ghost Foundation - https://ghost.org
