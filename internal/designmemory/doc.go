// Package designmemory defines the offline, pure-Go core for design memory.
//
// The current scope is the P0 interface baseline frozen on 2026-12-26:
//   - controlled target facts vocabulary and exact integer-unit quantities;
//   - typed, closed declarative predicates with fail-closed unknown semantics;
//   - per-stage reuse verdicts (deterministic stages only) inside a requested scope;
//   - trusted-library attestation boundary for the attested evidence basis;
//   - deterministic canonical JSON, semantic hash and content ID helpers.
//
// The package never calls EDA, the daemon, the connector, the network or the
// filesystem. CLI, capture, seal, storage, search and reuse-plan orchestration
// are later implementation steps and deliberately do not live here.
package designmemory
