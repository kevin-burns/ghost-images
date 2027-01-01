# Releasing

A pushed tag builds the binaries for macOS, Linux and Windows, on amd64 and arm64, and a draft
release. A person publishes the draft and then updates the Homebrew tap.

## Once: the signing secrets

The macOS binaries are signed with a Developer ID certificate and notarised by Apple, or macOS would
refuse to run them. The release workflow stops if one of these five repository secrets is missing:

```sh
gh secret set MACOS_SIGN_P12 -R kevin-burns/ghost-images < <(base64 -i <certificate>.p12)
gh secret set MACOS_SIGN_PASSWORD -R kevin-burns/ghost-images
gh secret set MACOS_NOTARY_KEY -R kevin-burns/ghost-images < <(base64 -i AuthKey_<key id>.p8)
gh secret set MACOS_NOTARY_KEY_ID -R kevin-burns/ghost-images
gh secret set MACOS_NOTARY_ISSUER_ID -R kevin-burns/ghost-images
```

How to make the certificate and the key is in `packaging/macos-signing.md` of
[staxdocs](https://github.com/kevin-burns/staxdocs), which uses the same ones.

## Each release

1. Write the section `## [X.Y.Z]` in `CHANGELOG.md`. It becomes the release notes.
2. On a Mac, run `make test-race`, because CI has no macOS, and `make release-check`, which builds
   everything into `dist/` and publishes nothing.
3. Merge to `main`, wait for green, then tag that commit:

   ```sh
   git switch main && git pull
   git tag vX.Y.Z && git push origin vX.Y.Z
   ```

4. Look at the draft on GitHub: it has its notes and six archives. Download the archive for your Mac and check that
   `spctl -a -vv -t install ghost-images` says `source=Notarized Developer ID` and that
   `./ghost-images version` prints X.Y.Z
   and the commit of the tag.
5. Publish the draft.
6. Update the tap, `kevin-burns/homebrew-tap`, with a pull request. Start from
   `dist/homebrew/Casks/ghost-images.rb` of step 2. Set the version, write `v#{version}` for the tag in
   each address, and take each `sha256` from `checksums.txt` of the **published** release, because a
   local build has others.
7. `brew install kevin-burns/tap/ghost-images`, then `ghost-images version`.

If a draft is wrong, delete the draft and the tag, fix the cause and tag again. Once a release is
published, do not change it or move its tag: make a new one.
