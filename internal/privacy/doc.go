// Package privacy sanitizes text before it is persisted or exported.
//
// What is redacted: PEM/PGP private keys (also unterminated), JWT/JWE,
// Authorization and Cookie headers, bearer tokens, known API key prefixes,
// credentials in URLs, values of sensitive names (env, JSON, YAML, query
// strings, CLI flags), long random-looking tokens and user patterns. Valid JSON
// documents (tool arguments) are walked so that nested sensitive keys are
// redacted. Binary, invalid UTF-8, oversized input and stray private key
// markers are blocked (ErrBlocked): nothing of them is stored.
//
// Limits — sanitization is best effort and does NOT guarantee anonymization:
//   - a secret in free prose, with no known format or sensitive name, passes
//     (e.g. "the password is hunter2", short or all-lowercase tokens, hex keys);
//   - encoded, encrypted, split or obfuscated secrets are not decoded;
//   - names, e-mails, hostnames, paths and other personal data are kept;
//   - random-looking tokens that include "/" or "." are only caught by name;
//   - over-redaction is expected (e.g. "secretary: x", source code such as
//     "password := read()");
//   - authentication files are recognized by path (SensitivePath): content
//     whose origin path is not declared by the caller cannot be excluded.
//
// Add project specific formats through the "privacy.patterns" configuration.
package privacy
