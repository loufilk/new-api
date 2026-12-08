module github.com/QuantumNous/new-api/tools/fingerprint-service

go 1.27.4

require (
	github.com/Ikaleio/dubias/sdk/go v0.2.2
	github.com/stretchr/testify v1.12.1
)

require (
	github.com/klauspost/compress v1.20.5 // indirect
	go.yaml.in/yaml/v3 v3.0.6 // indirect
)

replace github.com/Ikaleio/dubias/sdk/go => ./third_party/lmfpd
