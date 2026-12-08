# 릴리스 절차

[English](RELEASE.md)

릴리스는 `vX.Y.Z` 태그와, 맥 바이너리를 담은 GitHub Release, 그리고 tap 저장소의 Homebrew 캐스크다. 이 문서는 그 안에 무엇이 있고 어떻게 만드는지를 적는다.

## 릴리스에 들어 있는 것

- 이 저장소의 **GitHub Release `vX.Y.Z`**: `atlas-vX.Y.Z-darwin-arm64.tar.gz`, `atlas-vX.Y.Z-darwin-amd64.tar.gz`(각각 `atlas` 바이너리·`LICENSE`·`README.md`)와 `checksums.txt`(SHA-256). 릴리스 노트는 `CHANGELOG.md` 의 그 버전 절이다.
- 같은 계정 `homebrew-tap` 저장소의 **캐스크 `Casks/atlas.rb`**. 버전과 두 아카이브의 SHA-256 을 고정해서 `brew install <owner>/tap/atlas` 가 릴리스의 바이너리를 설치한다. 바이너리는 아직 공증되지 않아서, 캐스크가 설치 뒤 내려받기 격리 표시(`com.apple.quarantine`)를 지운다.
- 리눅스 바이너리는 올리지 않는다. `make linux` 로 직접 빌드한다.

## 예정

| 항목 | 비고 |
|---|---|
| 서명·공증(Developer ID, `notarytool`) | 그 전까지 캐스크가 격리 표시를 지운다. |
| 리눅스 바이너리와 리눅스 Homebrew | 그 전에는 `make linux`. |

## 릴리스 만들기

관리자가 쓰는 릴리스 스크립트가 2~6단계를 한 번에 한다. 손으로 되풀이할 수 있게 단계를 적어 둔다.

1. `CHANGELOG.md` 에 버전을 적는다: `Unreleased` 를 `## X.Y.Z — <날짜>` 로 바꾸고(릴리스 노트를 그 절에서 읽는다) `main` 이 깨끗하고 `make test` 가 통과하는지 본다.
2. 사용자가 읽을 수 있는 이 저장소의 `main` 에서만 빌드한다. 다른 사본에서는 빌드하지 않는다. 디자인 패키지는 `web/vendor/*.tgz` 에 들어 있어 `make web` 에 레지스트리 토큰이 필요 없다. `arm64`, `amd64` 각각: `CGO_ENABLED=0 GOOS=darwin GOARCH=<arch> go build -trimpath -ldflags "-s -w -X main.version=vX.Y.Z" -o atlas ./cmd/atlas`.
3. 바이너리를 `LICENSE`·`README.md` 와 함께 `atlas-vX.Y.Z-darwin-<arch>.tar.gz` 로 묶고 `shasum -a 256` 으로 `checksums.txt` 를 만든다.
4. 내보낼 빌드를 확인한다: `atlas -version` 이 `atlas vX.Y.Z` 를 찍고, `atlas init <작은 폴더> --no-open` 이 되고, 바이너리에 빌드한 기계의 경로가 없다(`-trimpath`).
5. 공개: `gh release create vX.Y.Z --target <main 의 커밋> --notes-file <노트> <아카이브> checksums.txt`. 태그는 GitHub 가 만들므로 따로 `git tag` 하지 않는다.
6. tap 의 캐스크를 고친다: `version` 과 두 `sha256` 을 `checksums.txt` 값으로 바꾸고 tap 의 `main` 에 push 한다.
7. 깨끗한 상태에서 확인한다: `brew install <owner>/tap/atlas && atlas -version`.

공개한 태그를 옮기거나 force push 하지 않는다.

## 자동 수집(선택, Witems 연결)

`atlas collector --install-agent` 는 맥에서 launchd, 리눅스에서 systemd user 타이머(`~/.config/systemd/user/atlas-collect.{service,timer}`)를 깐다. 자세한 것은 [HOST-MODE.md](HOST-MODE.md).
