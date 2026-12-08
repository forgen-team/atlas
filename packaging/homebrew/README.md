# Homebrew 틀

- `Casks/` — goreleaser 가 `dist/homebrew/Casks/atlas.rb` 로 만든다(`.goreleaser.yaml` `homebrew_casks`, 지금은 `skip_upload: true`). 여기에는 두지 않는다.
- `Formula/atlas.rb` — tap 저장소 `forgen-team/homebrew-tap` 의 `Formula/atlas.rb` 로 복사해 `VERSION`·`SHA256_*` 를 채운다. 절차는 [docs/RELEASE.md](../../docs/RELEASE.md).
