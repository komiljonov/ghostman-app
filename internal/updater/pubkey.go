package updater

// ReleasePublicKey is the base64 ed25519 public key every update must be signed
// with. Generate the pair with `go run ./cmd/release-keygen -out <path outside
// the repo>` and paste the printed public key here (README "Releasing"). While
// it is empty the app never offers an update: nothing could be verified.
const ReleasePublicKey = "tGnKk5HZHukWEo3B+/OjMsFaRoL8+B8L6Ig1BfRXOgo="
