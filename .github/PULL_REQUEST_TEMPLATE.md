## Summary
<!-- Briefly describe what this PR changes and why. -->

## Type of Change
- [ ] Bug fix
- [ ] New feature
- [ ] Security hardening
- [ ] Documentation / ops

## Verification Checklist
- [ ] `cd web && npm run build` passes (if UI changed)
- [ ] `go vet ./...` passes
- [ ] `go test ./... -race -count=1` passes
- [ ] `CGO_ENABLED=0 go build ./cmd/cadence` passes
- [ ] Tested in both Light & Dark themes (if UI changed)
- [ ] Updated docs / [SECURITY_THREAT_MODEL.md](SECURITY_THREAT_MODEL.md) if applicable
