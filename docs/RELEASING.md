# Releasing

A tag starts the release workflow. The workflow builds the binaries for macOS, Linux and Windows, on amd64
and arm64. It then makes a draft release. You publish the draft, and then you update the Homebrew tap.

## Once: set the signing secrets

The workflow signs the macOS binaries with a Developer ID certificate, and Apple notarises them. Without
this, macOS would refuse to run them. The workflow stops if one of these five repository secrets is missing:

```sh
gh secret set MACOS_SIGN_P12 -R kevin-burns/ghost-images < <(base64 -i <certificate>.p12)
gh secret set MACOS_SIGN_PASSWORD -R kevin-burns/ghost-images
gh secret set MACOS_NOTARY_KEY -R kevin-burns/ghost-images < <(base64 -i AuthKey_<key id>.p8)
gh secret set MACOS_NOTARY_KEY_ID -R kevin-burns/ghost-images
gh secret set MACOS_NOTARY_ISSUER_ID -R kevin-burns/ghost-images
```

To make the certificate and the key, follow `packaging/macos-signing.md` in
[staxdocs](https://github.com/kevin-burns/staxdocs). Both projects use the same certificate and key.

## Each release

**Do not change a published release, and do not move its tag.** Make a new release instead.

1. Write the section `## [X.Y.Z]` in `CHANGELOG.md`. It becomes the release notes.
2. On a Mac, run `make test-race`. CI has no macOS.
3. Run `make release-check`. It builds everything into `dist/` and publishes nothing.
4. Merge to `main` with a pull request.
5. Wait until the checks on `main` are green.
6. Tag that commit:

   ```sh
   git switch main && git pull
   git tag vX.Y.Z && git push origin vX.Y.Z
   ```

7. Open the draft on GitHub. Check that it has its notes and six archives.
8. Download the archive for your Mac.
9. Run `spctl -a -vv -t install ghost-images`. The output must contain `source=Notarized Developer ID`.
10. Run `./ghost-images version`. It must print X.Y.Z and the commit of the tag.
11. Publish the draft.

If the draft is wrong, do not publish it. Delete the draft and the tag. Correct the cause, then tag again.

## Update the Homebrew tap

Do this after you publish the release. Before that, the addresses in the cask do not work.

1. In `kevin-burns/homebrew-tap`, open `Casks/ghost-images.rb`.
2. Set `version`.
3. Set each `sha256` from `checksums.txt` of the **published** release. A local build has other checksums.
4. Open a pull request and merge it.
5. Run `brew update && brew upgrade ghost-images`.
6. Run `ghost-images version`. It must print X.Y.Z.

If you uninstall a test copy, set `HOMEBREW_NO_AUTOREMOVE=1` first. Without it, Homebrew can also remove
packages that other programs on your computer use.
