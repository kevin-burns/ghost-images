# ghost-images

A local image library and audit for [Ghost](https://ghost.org) sites. It finds every image your
posts and pages use, where each one is used, and which ones need attention: missing alt text, no
social card, broken links, images hosted on someone else's site.

Ghost's Admin API can upload an image but has no endpoint to list them. `ghost-images` rebuilds
the list by reading your posts and pages through Ghost's own APIs, so it is meant for Ghost(Pro)
and self-hosted sites alike.

**Status: in development. There is no release and no usable command yet.** The list below shows
what exists in the code today.

- [x] Find the images in a post, from its HTML or from the editor's own format (Lexical)
- [x] Read all posts and pages from a site, including feature images and social card images
- [x] Local index: every image, where it is used, and refreshes that fetch only what changed
- [ ] Commands to build the index and ask it questions
- [ ] Search and duplicates
- [ ] Audits: alt text, social cards, broken and external images
- [ ] Local web app
- [ ] Changes to a site: fill alt text, replace an image

## What counts as an image

| in the post | treated as |
|---|---|
| Image and gallery cards, and images inside HTML and Markdown cards | your content: has alt text you can set |
| Header, signup, product, call-to-action, audio and video cards | a card image: listed, but left out of the alt-text audit |
| The icon and thumbnail of a bookmark card | a link preview, taken from the linked page |

Card images are left out of the alt-text audit because Ghost has no field for their alt text. It
writes a fixed value or none, so there is nothing for you to correct.

Ghost serves resized copies of each upload. They are counted as the original, so one photo at
four widths is one image. `data:` images are ignored.

## What each key can read

Create a key in Ghost Admin under **Integrations**, as a custom integration. It gives you a
Content API key and an Admin API key.

| | Content API key | Admin API key |
|---|---|---|
| Published public posts and pages | yes | yes |
| Members-only and paid posts | only what the public sees; reported as not fully read | yes |
| Blocks hidden from the public inside a public post | missing, and Ghost gives no sign of it | yes |
| Drafts | no | yes |

With a Content API key, `ghost-images` therefore never calls an image unused. A staff access
token also works in place of an Admin API key, with the permissions of that staff member.

How keys are handled:

- An Admin API key is never sent. Each request carries a token signed with it, valid for four
  minutes. Ghost takes a Content API key as part of the request address.
- Keys and tokens are removed from error messages.
- Redirects are refused, so a key cannot follow one to another server. If your site sits behind a
  login gateway, use an address that reaches Ghost directly.
- An Admin API key needs an `https` address, unless the site runs on your own computer.

If the number of posts read does not match the number Ghost reports, the read fails instead of
giving you a list with gaps.

## The local index

What was read is kept in one SQLite file on your computer. Nothing is sent to any other service.
The file holds the titles of your drafts, so on macOS and Linux it is created readable only by you.

A refresh asks Ghost for the id and time of every post and page, fetches the ones whose time
changed, and removes the ones that are gone. If anything fails on the way, the index stays as it
was. Switching between a Content API key and an Admin API key reads everything again, because
the two see different things.

Two limits come from Ghost:

- **Unused images** are the ones the index has seen in a post before and no longer finds in any.
  Ghost does not list uploads, so an image that was already unused before the first refresh
  cannot be found.
- A draft with no text can change without its time changing. A full refresh picks that up.

## Changes to your site

Nothing here can change a site yet. When it can, these rules apply:

- Read-only mode uses a Content API key, which Ghost itself does not allow to write.
- `plan` shows the changes and `apply` makes them. No other command writes to a post.
- Each post is saved to your computer before it is changed.
- `apply` reads the post again just before writing and skips it if it was edited after `plan`.

The last check is needed because Ghost's own protection does not cover alt text. On Ghost 6.85,
a change to a post's body with an out-of-date timestamp was refused, but the same request for the
feature image's alt text was accepted. A short gap remains between the last read and the write,
and the saved copy is the way back if someone edits the post in that gap.

## Development

You need the Go version in [go.mod](go.mod), and [golangci-lint](https://golangci-lint.run) for
`make lint`.

```sh
make test               # unit tests; they never call a live site
make lint
make precommit-install  # install the git hooks
```

Lint and security suppressions (`//nolint`, `#nosec`) are refused by a hook and in CI: fix the
code instead. The `private-terms` and `strategy-terms` hooks read word lists that are not in this
repository, so they fail on any other clone. Skip them with
`SKIP=private-terms,strategy-terms git commit`.

Design decisions, the Ghost behaviour they rest on, and the package layout are in
[docs/DESIGN.md](docs/DESIGN.md). To report a vulnerability, see [SECURITY.md](SECURITY.md).

## Licence

[MIT](LICENSE)
