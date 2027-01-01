# ghost-images: design decisions

Settled 2027-01-01 before any code existed. A decision here is a hypothesis, not a
constraint: if the code shows one is wrong, say so and change this file in the same commit.

## What it is

A small Go CLI that builds a local library of every image used in a Ghost site and audits it.
It is for anyone running Ghost, on Ghost(Pro) or self-hosted, so v1 uses nothing beyond
Ghost's own Content and Admin APIs.

## Principles

- **Say how complete "where used" is**, not just the count. An image shows as unused only when
  every post was read with an Admin API key; posts the key could not read (members-only, see the
  facts table) make the result partial, and the UI says so. With a Content API key nothing is
  ever called unused.
- Dedupe by content hash, and replace keeps the image's URL where Ghost allows it.

## Facts the design rests on

| fact | source | status |
|---|---|---|
| The Admin API has no endpoint to list images, only `POST /admin/images/upload/` | docs.ghost.org/admin-api images page | verified from docs 2027-01-01 |
| So the library is rebuilt by reading every post and page | follows from the row above | |
| `feature_image_alt` can be written with `PUT /admin/posts/{id}/`; over 191 characters Ghost answers 422 and writes nothing | throwaway drafts, Ghost 6.85 | verified live 2027-01-01 |
| Ghost's own collision check does not cover every field: with an old `updated_at`, a `lexical` change gets 409, but `feature_image_alt` and `custom_excerpt` changes are accepted | same | verified live 2027-01-01; other fields not tested |
| `updated_at` moves on every PUT to a post that has a body, even when the value is the same. On a draft created without a body it did not move, although the new alt text was stored | same | verified live 2027-01-01; cause unknown |
| In the alt text of a Markdown image, Ghost drops characters written as an escape or an entity | markdown-it 14.4 in kg-markdown-html-renderer 7.2, and a throwaway draft on Ghost | verified 2027-01-01 |
| `updated_at` is in whole seconds, so two changes within one second have the same time | 49 of 49 posts and pages, and a draft written three times in one second | verified live 2027-01-01 |
| `limit=all` returns at most 100 posts, so the crawl must page | the Admin API answered with `limit: 100` | verified live 2027-01-01 |
| Header, signup, product, call-to-action, audio and video cards have no alt text an author can set; Ghost writes a fixed one or none | card source, TryGhost/Koenig `kg-default-nodes` | read 2027-01-01 |
| `html` and `lexical` give the same images with the same alt text | 48 posts and pages on one site, which use image, gallery, HTML and Markdown cards | verified live 2027-01-01; other cards covered by unit tests only |
| Apple's on-device Foundation Model accepts image input | Apple's doc page did not render for a fetch | **unknown: no Apple route in v1** |
| The Content API is read-only (GET only) and its keys are safe to expose | docs.ghost.org/content-api | verified from docs 2027-01-01 |
| Content API posts and pages include `html`, `feature_image`, `feature_image_alt`, `og_image`, `twitter_image` | docs.ghost.org/content-api/posts, /pages | verified from docs 2027-01-01 |
| The Content API serves published content only | docs: "delivers published content"; drafts not explicitly excluded | implied, not checked live |
| Members-only and paid posts answer a Content API key with `access: false`, and `html` is empty or cut at the paywall | TryGhost/Ghost source, `post-gating.js` and the `posts.js` output mapper, main branch | read 2027-01-01, not checked live |
| Blocks hidden from the public inside a public post are removed from `html` with `access: true`, so nothing shows they are missing. A Content API key can never prove an image is unused | same | read 2027-01-01, not checked live |
| `lexical` is always removed from Content API answers, so reading uses `html` with both keys | same | read 2027-01-01, not checked live |
| A browse request takes `filter=id:[a,b]` and returns drafts too | 45 posts asked for by id | verified live 2027-01-01 |
| An upload is stored twice: processed under its own name (at most 2000 pixels wide, JPEG at 80%, metadata removed) and untouched with `_o` added | docs.ghost.org/config, "Image optimization"; `images.js` in the Ghost source | verified live 2027-01-01: 93 of 93 images on one site have an `_o` file, and 49 of those have more pixels |
| Older versions put `_o` before the number: `photo_o-2.jpg`, not `photo-2_o.jpg` | `getOriginalImagePath` in the Ghost source | read 2027-01-01; covered by a unit test |
| The API never mentions the `_o` file, so the only way to know is to ask for it | Admin API images pages | verified from docs 2027-01-01 |
| A card uses its own image, then the feature image, then a site-wide one, and never the other card's | `og-image` and `twitter-image` in the Ghost source | read 2027-01-01 |
| `/content/images/size/w600/…` returns a smaller copy; a size the site does not have redirects to the full file | 4 uploads on one self-hosted site, sizes w600 and w477; not checked on Ghost(Pro) | verified live 2027-01-01 |
| Ghost(Pro) serves uploads from `https://storage.ghost.io/c/<id>/content/images/`, not from the site's own domain, so another host does not mean an external image | the home pages of four hosted sites | verified live 2027-01-01 |
| Resized copies and `_o` files work at that address too | the same sites: 15 of 15 images on three of them have an `_o` file, 0 of 5 on demo.ghost.io | verified live 2027-01-01 |
| A picture chosen in Ghost's Unsplash picker is not copied: the post stores its images.unsplash.com address, 2000 pixels wide, with the credit as caption | `UnsplashImage.tsx` and `UnsplashPlugin.tsx` in the Ghost source | read 2027-01-01, not checked live |
| Ollama's cloud models can be used through the Ollama on your own computer, so a local address does not mean that images stay there | docs.ollama.com/cloud | verified from docs 2027-01-01 |
| Ollama's cloud models do not support structured outputs | same | verified from docs 2027-01-01 |
| Ollama models differ in how far thinking can be turned down; `/api/show` lists the values. GLM 5.3 Flash has no off and uses `max` unless told otherwise | docs.ollama.com/capabilities/thinking, and `/api/show` | verified live 2027-01-01 |
| Only Ollama's model list (`/api/tags`, `remote_host`) says that a model runs in the cloud; `/api/show` did not | Ollama 0.40 | verified live 2027-01-01 |
| `reasoning_effort` takes other values on each Mistral model. `low` works on GLM 5.3 Flash, Mistral 5 Nano and Mistral Large 4; Mistral 5 Nano refuses `none`, `medium` and a `temperature` of 0 | docs.mistral.ai, Reasoning, and the API's answers | verified 2027-01-01; Large 4 from docs only |
| Mistral takes images up to 20 MB, as PNG, JPEG, GIF or WebP | docs.mistral.ai, Known limitations | verified from docs 2027-01-01 |
| Mistral's chat API takes images, as an address or as base64 | docs.mistral.ai, Vision | verified from docs 2027-01-01 |
| `order=id asc` gives stable pages with no repeats | 45 posts in pages of 15 | verified live 2027-01-01 |
| Images are also in tags (`feature_image` and social cards), users (`profile_image`, `cover_image`), newsletters (`header_image`) and settings (`logo`, `icon`, `cover_image`, social cards, `portal_button_icon`) | `schema.ts` and `default-settings.json` in the Ghost source; the field names in the Admin API's answers | read 2027-01-01; names verified live 2027-01-01 |
| An integration's Admin API key may read those four, but not snippets or theme settings. A Contributor's staff token may not read newsletters | `middleware.js` and `permissions-data.ts` in the Ghost source | read 2027-01-01, checked live with one staff token only |
| `order`, `fields` and `filter=id:[a,b]` work on tags, users and newsletters too. Settings have no time of change, and the Content API leaves the time out of tags | 104 tags, 3 users and 1 newsletter on one site; `clean.js` in the Ghost source | verified live 2027-01-01; Content API read only |
| A staff access token sees every post | tested with one token only; other roles may see less | **unverified for the Author and Contributor roles** |

## Decisions

| # | decision | choice |
|---|---|---|
| 1 | form | small Go CLI, one static binary, released through a Homebrew tap; no Swift app, no Rust |
| 2 | index | local SQLite with full-text search, rebuilt by crawling the Admin API; no hosted service |
| 3 | image editing | out of scope; crop and format are other tools' jobs |
| 4 | audience | all Ghost users, on Ghost(Pro) or self-hosted, so v1 depends only on Ghost's APIs |
| 5 | writes | `plan` shows changes, `apply` makes them; nothing writes without `apply` |
| 6 | the one constraint | writing to live posts. Before any write, keep a copy of the post; refuse the write if the post's `updated_at` changed since `plan`. Ghost does not enforce this for alt text, so `apply` re-reads the post just before each write and compares both `updated_at` and the current value of the field it will change. An edit that lands between that read and the write can still be missed; the kept copy is the recovery |
| 7 | models | optional. Audits run with no model. AI features appear when a provider is configured: Ollama (local and cloud), Mistral, OpenAI, OpenRouter, Anthropic, Gemini. The user picks one; there is no default |
| 8 | relation to other tools | standalone; agent skills can wrap the CLI |
| 9 | licence | MIT |
| 10 | interface | `ghost-images serve` runs a local web app and prints its address, plus the CLI for scripts and agents. Bound to 127.0.0.1 only, a random code in the address for each launch, a check against cross-site requests, assets embedded in the binary (no CDN), and no key ever sent to the browser |
| 11 | permissions | read-only mode runs on a Content API key, so Ghost itself refuses writes. Write mode needs an Admin API key and an explicit switch; the mode band shows the current mode on every screen. Every write still goes through `plan` and `apply` |
| 12 | look | mockups in `docs/mockups/` (open `index.html`): a photographer's contact sheet, problems circled in red, grey band for read-only, striped amber band for write mode. System fonts only. The real app starts from this HTML and CSS |

## v1 scope

Read-only features are built first; features that write to Ghost come after the `plan`/`apply`
safeguards in decision 6 exist and are tested.

**Library**

1. **Index**: every image in posts, pages and feature images, with caption, alt text, filename
   and every place it is used. Resized copies of one upload are collapsed into it. Each image
   has two addresses: the one posts use, which identifies it, and the original file (`_o`).
   Anything that looks at the picture itself (size, duplicates, descriptions, thumbnails to
   judge by) uses the original; anything that finds or changes a use takes the other.
2. **Incremental refresh**: re-crawl only posts whose `updated_at` changed. A draft without a
   body can change without it (see the facts table), so a full refresh stays available. A
   refresh lists every id and time first, so it also finds deleted posts. It reads everything
   again when the key sees more or less than the last one did.
3. **Search**: by caption, alt text and filename; credit, folder and note when item 6 exists.
4. **Where used**: every post, page and feature image that uses an image. An image stays in the
   index after its last use, and that is the only way an unused one is found: Ghost does not
   list uploads, so images already unused before the first refresh stay unknown. "Unused" means
   that no post, page, tag, author, newsletter or site setting uses it. Theme files and settings,
   code injection, snippets and emails that are not posts are not read, and the output says so.
5. **Copy card**: put a ready Ghost image card (image, caption, alt text) on the clipboard.
6. **Organise**: photographer credit, folders, notes, and hiding an image from views. Stored in
   the local index only; nothing is written to Ghost.
7. **Duplicates**: flagged by identical original file, and by filename as a hint. No image is
   deleted from Ghost. Not built: finding a picture that was resized or saved again, which means
   downloading and decoding every image, and merging duplicates in the index.
8. **Browse**: the local web app (decision 10), with thumbnails, search and copy buttons.

**Audits**

9. **Alt-text audit**: missing alt text, and alt text that is a filename, a copy of the caption
   or a placeholder word. Images in cards whose alt text Ghost fixes are left out, because
   nobody can correct them. Only texts that are certainly not a description are reported; a
   short one is not a problem. With a model configured, a suggested text the user approves.
10. **Search by content**: with a model configured, a short description of each image, indexed
    so images can be found by what they show.
11. **Social card coverage**: posts where a card has no image of the post's own, and posts where
    only one card was set and the other falls back to a different picture. Falling back to the
    feature image for both is counted, not reported: it works.
12. **Broken and external images**: references that fail, and images served from another host.
13. **Agent mode**: `--json` on every command.

**Writes (after the safeguards)**

14. **Fill alt text** into posts that use the image, feature images included. An accepted text goes
    only into the places that have one: the post, image and role it was accepted for. By default
    only missing alt text is filled; replacing weak alt text needs an explicit flag.
15. **Replace an image** across every post, page and feature image that uses it.
16. **Start a post**: create a draft with the image as its feature image. Drafts only.
17. **Re-host external images**: upload them to the site and update the posts that use them.

Keep the CMS behind one interface in the code (a port), with Ghost as its only adapter in v1, so a
second backend does not mean a rewrite.

Later: upload that cleans the image first (resize, WebP, strip EXIF/GPS, alt text); oversized
originals; originals that expose where a photo was taken; licence tracking; several sites in one config; and unused-image detection for
self-hosted installs (look at ghost-purge-images first).

## Changing a site

For decisions 5, 6 and 11 and item 14. Decided 2027-01-01.

- **First, accepted alt texts only.** Items 15 to 17 come later and use the same safeguards.
- **Two locks.** A command that writes needs `GHOST_IMAGES_WRITE=1` in the environment, and then
  asks, or is told `--yes`. Without the setting no object that can write is made. Any key that can
  write will do: an Admin API key or a staff access token.
- **`plan` reads each post as it is now** and says what would change and what would not, and why.
  It compares the post's time with the last refresh: a post changed since then is left out until
  the next one, because the text was accepted for the post as it was.
- **`apply` shows the same plan**, and after the yes it reads each post again just before the write. It
  keeps a copy first, then sends all changes to that post in one request, then checks the answer. A
  write that goes wrong stops the run. The index is refreshed at the end.
- **Weak texts are kept** unless `--replace` is given, as in item 14.
- **What can be changed**: the feature image, image cards and galleries. In the stored post only the
  alt text itself is replaced; every other byte is sent back as it came.
- **HTML and Markdown cards need permission.** There the alt text is part of text that the author
  wrote. `plan` and `apply` warn about each such place and leave it alone, also when other places of
  the same image are changed. With `--cards` they change its alt text too, and nothing else in the
  card. A place whose alt text cannot be told apart safely from the text around it is still left out.
- **A Markdown image takes only plain text.** Ghost drops a character there that is written as an
  escape or an entity, so the text is written as it is. A text that Markdown could read as formatting
  is left out in the plan, with the reason.
- **`undo <n>` takes back one write.** It puts the old alt texts back where the new ones are still
  there, and refuses where someone has edited them since. Other edits to the post stay. It may
  change cards only if the write could. It is a write too: same locks, same copy, same history. What
  has not been taken back, or has been brought back by a later undo, can be undone again. The
  suggestions go back to the review list as open.
- **No guessing.** An image can be in a post twice, with two different old texts. If both got the same new
  text, `undo` could not tell them apart, so one is filled and the other is left out with a note.
  After a write that goes wrong, the new texts on the site show that it was made. Old texts do not
  show that it was not, because Ghost may finish later. Only a refusal does; otherwise the outcome
  is recorded as not known.
- **`history` lists the writes**, and `history copy <n>` prints the kept copy of the post. Both are in
  the local index file, so deleting that file loses them.

## Suggesting alt text

For items 9 and 14. Built: the "decorative" mark, suggestions from Ollama and Mistral, and the review
list. Not built: the other providers, and a model that proposes "decorative" or a note. Accepted
texts are written by `apply`; see "Changing a site".

- **A model that sees the image, given the post as context.** The image says what is there; the
  post says what matters and what things are called. Post text alone is not enough: it produces a
  summary of the post, which the title already gives, and can claim things the image does not show.
- **The context** is the post title, the caption, and for an image in the text the nearest heading
  and the passages around it; for a feature image, the first passage. It is read from Ghost when it
  is needed and not kept in the index, because it can come from a draft.
- **Three outcomes, not one.** The W3C guidance (w3.org/WAI/tutorials/images) treats these apart:
  a simple picture gets a short description; a chart, diagram or screenshot gets a short
  description, and a note if the post does not carry its information as text; a decorative image
  gets an empty alt text.
- **Decorative is the author's decision**, as the W3C says. The model may propose it. The answer takes
  the image off the audit's list.
- **Kept in SQLite**: the decorative marks, and the chosen provider and model. They go in tables that
  a refresh, full or not, never touches. They cannot be read again from Ghost, so deleting the
  index file loses them, and the README says so. API keys are never stored:
  they come from the environment.
- **Length**: at most 191 characters, which is Ghost's limit for a feature image, used for every image.
- **Nothing is written without approval**: suggestions go to a review list, then `plan` and `apply`.
- **Providers**: Ollama, local or cloud; Mistral, a European company; OpenAI; OpenRouter; Anthropic;
  Gemini. A local model of a few billion parameters may be too weak, so none is the default. Ollama
  and Mistral come first. Answers must not depend on structured outputs, which Ollama's cloud
  models lack.
- **Privacy**: before a cloud model is used, say that images and post text, and drafts if they are
  included, leave the computer. Drafts are left out unless asked for. Ollama's cloud models count as cloud, even at a local address.
- **The processed file is sent, not the original** (decided 2027-01-01). Ghost has removed its metadata,
  and up to 2000 pixels wide is enough to describe. This is an exception to the rule in item 1.
- **Recommended models** (decided 2027-01-01 after a trial on 20 published images): GLM 5.3 Flash, on
  Ollama's cloud or on Mistral, and Gemma 4 12B for images that must stay on one's own computer. Every
  model made mistakes, so a person reviews each text.

## People, agents and automation

Decided 2027-01-01: the commands come first, and agents use them. The rest is a proposal. A person,
a coding agent and an unattended run should all be able to do the same work, so there is one set of
use cases with thin front ends on top.

| who drives | front end | state |
|---|---|---|
| a person | commands and the web app | both exist; the web app cannot write yet |
| an agent with a shell | the same commands with `--json` | works today |
| an agent without a shell, such as a desktop app | `ghost-images mcp`, a local MCP server over stdio | later |
| nobody: a scheduled run | commands with a configured model | later |

- **The commands come first.** An agent with a shell needs nothing more than
  a skill that explains them, as the ghost-publish skill does for Ghost's own `ghst`. An MCP server is added
  when the alt-text work has settled, and holds no rules of its own.
- **What MCP adds** is reach to agents without a shell, and answers that carry the picture itself.
- **An agent can be the vision model.** It already sees images, so it needs no model set up in
  ghost-images. The tool hands out the next image with its context; the agent hands back a
  suggestion. A configured model fills the same list in an unattended run.
- **One review list.** Each suggestion records who made it (a person, an agent or a model), so all
  of them are checked in the same way.
- **Agents may change local data**: suggestions, credits, folders and notes. Changing the site
  stays with `plan` and `apply`, and the MCP server gets no `apply` tool.
- **Text from posts is data.** Titles, captions and post text reach the agent marked as content
  from the site, because a guest post could contain instructions.
- **No hooks in ghost-images.** An agent's own hooks can already run any command.

## The web app

Decided 2027-01-01. `ghost-images serve` starts it and prints the address to open; it starts no other
program. The mockups in `docs/mockups` set the look. Where they differ from this section, this
section counts.

**First version**: the library, one image, the audits and the review of alt texts. It cannot change
the site: it is given no object that can write, and the band at the top says so. `plan`, `apply` and
`undo` stay in the terminal until the Changes screen is added.

**Write mode, later**: only if the app is started with `GHOST_IMAGES_WRITE=1`, as for `apply`. There is
no switch in the browser, and no page asks for a key.

**Who can reach it**
- It listens on 127.0.0.1 only, on a free port or the one given with `--port`.
- Each launch makes a random code, and every path of the app begins with it:
  `http://127.0.0.1:<port>/<code>/`. A request without the right code is refused, with the same
  answer whether it is missing or wrong, and the code is compared in constant time. No link, form,
  redirect or asset leads outside it, and it is printed nowhere but in the address. The code is
  visible in the browser history, and it stops working when the app stops. There is no cookie:
  Safari's WebKit drops a `Secure` cookie on `http://127.0.0.1`, and one without it was not wanted.
- A request whose `Host` is not the exact address is refused, which stops DNS rebinding.
- Every change is a POST, checked with `http.CrossOriginProtection`.
- A strict Content Security Policy: scripts and styles only from the app itself, none inline. No
  referrer is sent. Text from posts is always escaped.
- No key, and no error that could hold one, reaches the browser.

**Pictures** are loaded by the browser from where the post has them, as on the blog itself. The app
does not fetch them for the browser. For an upload the sheet asks for Ghost's 600-pixel copy; Ghost
redirects to the full file if there is none.

**Large sites**: the library has pages of 60 frames, and pictures load when they are scrolled to.

**Long work**: a refresh, the audits that ask other servers, and a run of suggestions go on in the
background, one at a time. Every page shows that one is running.
- A run of suggestions shows a progress bar, "12 of 340", the file name, the failures so far and,
  from the pace up to then, about how long is left. Work that cannot be counted shows that it is
  busy, without a made-up percentage.
- It has a Stop button. Each suggestion is kept as it arrives, so a stop loses nothing, and the
  next run goes on from there. Suggestions can be reviewed while the run continues.
- Before a run the page says how many places there are, which model is asked and who receives the
  images. Drafts are left out unless a box is ticked.
- Closing the browser does not stop the work. Ending the program does.

**Without JavaScript** everything works, with a page that reloads itself every 30 seconds during
long work and has an Update link. The script adds the live progress and the keys for reviewing,
which can be turned off. The index keeps that choice, because the address changes at each launch.

**Colours**: light, or dark in graphite rather than black, as the computer is set. A switch for auto,
light and dark is on every page once there is an index, which keeps the choice. The film of the
contact sheet is dark in both.

**One set of rules**: what the commands and the web app both need, such as the alt-text audit of an
index, the remembered model and finding an image by name, moves out of `internal/cli` into the use
cases. `internal/web` does not import `internal/cli`, or the other way round.

## How it is verified

- Parsing and audit rules (images out of post HTML and Lexical, alt-text quality): unit tests
  written first.
- Admin API client: recorded responses, no live calls in the test suite.
- Write behaviour of the Admin API: probed live against throwaway drafts on 2027-01-01, before any
  write code. The results are in the facts table.
- Model output: judged by a person on a sample, not tested automatically.

## Package layout

Checked on 2027-01-01 against Clean Architecture (Martin) and A Philosophy of Software Design
(Ousterhout). Dependencies point towards `library`; packages are created when their first code is.

| package | holds | may import |
|---|---|---|
| `internal/library` | images, their uses, how complete the crawl was; the CMS and index ports | standard library only |
| `internal/audit` | the audit rules over library types, and the ports for asking whether an image loads, for comparing files and for reading what the alt-text audit needs | `library` |
| `internal/change` | `plan` and `apply`, the kept copy, the conflict check; the write port | `library` |
| `internal/ghost` | the Ghost adapter: API client, card markup, Lexical, URL layout | `library`, `change` |
| `internal/index` | the SQLite adapter | `library`, `suggest`, `change` |
| `internal/webcheck` | asks any web server whether an image loads, how large it is and what is in it; separate from `ghost` because it follows redirects and must never hold a key | `audit`, `suggest` |
| `internal/suggest` | which places to ask about, which model is chosen, the question, the checks on an answer, the review list and its decisions; the ports for models and for keeping suggestions and settings | `library`, `audit` |
| `internal/describe` | the model providers, Ollama and Mistral | `suggest` |
| `internal/version` | the version set at build time | nothing |
| `internal/web`, `internal/cli` | the two ways in; they translate and hold no rules | the use cases, never an adapter |
| `main` | the only place that builds adapters and connects them | everything |

- Reading and writing are separate ports, so read-only mode is given no object that can write.
- Ghost's formats stay in `internal/ghost`, including which cards have a fixed alt text. The rest
  of the code sees only a role on each image use.
- Knowingly broken: `library` is a broad name for a core package. It is kept because it is the
  product's own word. If it starts to collect unrelated code, split it by use case.
