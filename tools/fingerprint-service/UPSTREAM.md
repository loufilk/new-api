# SDK and reference provenance

- SDK project: https://github.com/Ikaleio/dubias
- SDK documentation: https://lm.ikale.io/docs/en/sdk
- Go module: `github.com/Ikaleio/dubias/sdk/go v0.2.2`.
- Upstream tag: `sdk/go/v0.2.2`.
- Upstream commit and reported `sdk_commit`: `f5eab0c409da9a8253b311f84d742cb5b993cd48`.
- Go module checksum: `h1:nJCavhOnyDzxmSKVY2wpAx+384KIaDwPkDRLTtniBHw=`.
- Upstream module-file checksum: `h1:m0DEuPKAdepmQgFDtigkPYooBVZv/smNX+WZpp9Ekg8=`.

The SDK was downloaded with `go mod download` and the default Go checksum
database enabled. Its Go sources, templates, README and MIT license are copied
from that module into `third_party/lmfpd`. Version 0.2.2 moved the module from
`github.com/Ikaleio/lm-detector/sdk/go` to `github.com/Ikaleio/dubias/sdk/go`;
the service imports and local replacement use the new declared path.

The bundled module's dependency manifests are maintained locally: compression
uses `github.com/klauspost/compress v1.20.5`, which raises the bundled module's
minimum Go version to 1.25. All executable builds use the repository's Go 1.27.4
toolchain. `SDK_SHA256SUMS` records the exact bundled files, including these
manifest updates. The SDK's implementation files match the tagged module.

The previous snapshot came from the user's `sdk.rar`, whose SHA-256 was
`0b6a63df387b62b7606ff68a70142f745b7e0aea140186e56f3fd692aaa947ba`, and reported
compatibility identifier `f920cfe2ff0bab94989ce01ac061e21425b6e321`. The tagged
release replaces that snapshot; Git retains the previous source and manifest.

The service's local `replace` directive keeps SDK compilation independent of a
remote SDK fetch. It calls the SDK's single-local-directory `Load` branch,
`GenerateChallenges`, `ParseNumbers` and `Analyze`. The SDK's network request
and cache functions are not called by the service.

The reference pair and saved numeric scoring fixture remain pinned to the
previous New API fingerprint implementation:

- `data/unified_bank.json`:
  `dc478b8eb023ba5aa14718b7633fda3695bb7c9f5485add0c4c02417a953ebc0`
- `data/shared_detector.bin`:
  `59dffad8128dca8bcf0cfb024f0fcebe7f0b7d7fbae3583b4b5d1418c18e601f`
- `testdata/reference_samples.json`: three saved numeric reference replies whose
  expected leading model is `claude-haiku-4.5`.

These hardcoded digests check the selected local bytes independently of any hash
reported by the bank itself. The SDK additionally verifies the bank build,
model IDs and response counts against the detector before scoring.
