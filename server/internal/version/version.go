package version

// Version is the application semantic version (overridable via -ldflags).
var Version = "1.0.0"

// EmbeddedUpdatePubKeyHex is an optional Ed25519 public key (hex-encoded, 64 chars)
// baked in at build time via -ldflags.
var EmbeddedUpdatePubKeyHex = ""
