# Pre-simulation calibration fixtures

`TestPresimCalibrationFixtures` scans `*.presim.json` in this directory and
checks both the geometric baseline and the human-review sidecar.

## Fixture schema

```json
{
  "title": "board name",
  "source": "relative/path/to/pcb-dump-with-copper.json",
  "provenance": "where the dump came from and why it is reusable",
  "reviewStatus": "provisional | pending-human | human-confirmed",
  "reviewer": "required once human-confirmed",
  "clearThresholdMil": 600,
  "negativeControlRemoveFills": true,
  "declaredPairs": [{"positiveNet": "CH2_P", "negativeNet": "CH2_N"}],
  "referenceModel": "adjacent | adjacent-coplanar | nearest-plane",
  "coplanarMaxGapMil": 20,
  "referenceNets": ["GND"],
  "netReferenceDomains": {"SIG_ANALOG": ["AGND"]},
  "findings": [
    {
      "type": "return-path-risk",
      "classification": "optional evidence classification matcher",
      "net": "NET",
      "layer": 2,
      "maxUncoveredRunMil": 120.0,
      "confidence": "high | medium | low",
      "verdict": "pending | true-positive | accepted-feature | false-positive",
      "note": "human review context"
    },
    {
      "type": "critical-net-length",
      "classification": "declared-diff-pair",
      "net": "CH2_N",
      "confidence": "medium",
      "verdict": "pending",
      "note": "non-return-path findings omit layer/maxUncoveredRunMil"
    }
  ]
}
```

## Rules enforced by the test

- `reviewStatus` must be `provisional`, `pending-human` or `human-confirmed`.
- Finding `type` defaults to `return-path-risk`; supported types are the four
  pre-sim rules. `return-path-risk` findings require positive
  `layer`/`maxUncoveredRunMil` and unique net; non-return-path findings omit
  those geometry fields. Every finding needs `net`, `confidence`
  (`high`/`medium`/`low`), a valid `verdict`, and a non-empty `note`.
  Optional `classification` matches `evidence.classification`.
- `declaredPairs` entries must name two distinct non-empty nets and are injected
  as declared differential pairs for offline critical-net checks.
- Optional `referenceModel`, `coplanarMaxGapMil`, `referenceNets` and
  `netReferenceDomains` override the fixture's `Config` (default remains
  `adjacent`) and are validated with `validatePcbPreSimConfig` (unknown model,
  non-positive coplanar gap, non-GND-like nets, empty domain keys/lists fail).
  Domain keys may be exact signal net names or `*` wildcard patterns (e.g.
  `EL_CH*`); exact names win, then the most-specific pattern. Reference names
  are GND-like (`gnd` or `vss` aliases such as `VSS`/`AVSS`/`VSSA`).
  The baseline, `clearThresholdMil` check and negative-fill control all run
  with that fixture config, so a mode-specific fixture proves its own mode
  clears/reports under the same reference model.
- `human-confirmed` is a signed claim: `reviewer` must be non-empty and every
  verdict must be non-`pending` (the note is already mandatory for every
  finding). A half-signed sidecar fails the test instead of passing as
  calibration evidence.
- `provisional` / `pending-human` fixtures are allowed but still log
  `HUMAN REVIEW PENDING`; do not treat them as human-signed calibration.
- Every observed default finding must match a fixture finding (type+net; for
  `return-path-risk` layer/run within ±1mil) and every fixture finding must be
  observed; multiple finding types for one net are supported.
- `clearThresholdMil` (when present) must clear all `return-path-risk` baseline
  findings.
- `negativeControlRemoveFills` checks that removing materialized GND fills makes
  previously clean nets report additional `return-path-risk` findings.
- `confidence` is part of the sidecar contract and is checked against the
  observed finding confidence.
- Offline/dump net-length fallback sums tracks + flattened arcs
  (`track+arc-sum`), matching live `pcb.report` arc lengths.
- `BenchmarkPresimReferenceModes` (in
  `pcb_check_presim_calibration_test.go`) loads every fixture source dump and
  benchmarks `adjacent`, `adjacent-coplanar` and `nearest-plane` per board:
  `go test ./internal/app -run '^$' -bench '^BenchmarkPresimReferenceModes' -benchtime=5x -benchmem`.

## Mode-specific signed baselines (human-confirmed, reviewer `85124`)

The default stays `adjacent`; in addition to the four default-mode fixtures
(87 findings), three mode-specific fixtures are signed and run by
`TestPresimCalibrationFixtures`:

- `easyduck-adjacent-coplanar.presim.json` — same EasyDuck source as the default
  fixture; `referenceModel=adjacent-coplanar`, `coplanarMaxGapMil=20`, 2 high
  `return-path-risk` findings (`DATA` layer1 193.41mil, `TX_ENABLE` layer1
  100.10mil; adjacent baseline 8), both `true-positive`;
  `clearThresholdMil=600`; negative-fill control on.
- `openemg4-afe-nearest-plane.presim.json` — same OpenEMG 4-layer AFE source;
  `referenceModel=nearest-plane`, `coplanarMaxGapMil=20`, 27 high
  `return-path-risk` findings (adjacent baseline 37; 10 removed, 24 runs
  shortened, none added), all `accepted-feature`; `clearThresholdMil=1100`;
  negative-fill control on.
- `openemg4-afe-nearest-plane-agnd-domains.presim.json` — same OpenEMG 4-layer
  AFE source; `referenceModel=nearest-plane`, `coplanarMaxGapMil=20`,
  `netReferenceDomains={"EL_CH*":["AGND"],"BIAS_DRV*":["AGND"]}`; 28 high
  `return-path-risk` findings (nearest baseline 27 plus `EL_CH15_N` layer16
  132.24mil which was previously covered only by GND; 7 runs changed, none
  removed), all `accepted-feature`; `clearThresholdMil=1100`; negative-fill
  control on.

All three mode fixtures were reviewed via the AI notes retained at
`D:\easyeda-presim-verify\candidates\reference-modes\` and human-confirmed by
reviewer `85124` on 2026-12-26; the AI notes are not the signature. All pass
exact baseline, clear-threshold and negative-fill checks under their mode
config.

## Current fixtures (human-confirmed, reviewer `85124`)

All seven fixtures are signed (`reviewStatus: human-confirmed`, reviewer `85124`):
four default `adjacent` baselines plus the three mode-specific baselines above.

The checked-in `*.source.json` files are minimal calibration inputs trimmed to
the fields consumed by `loadPresimBoardDump` (`copperLayers`, `stackup`,
`semanticSha256`, `capturedAt`, component pads, and copper
`lines`/`arcs`/`vias`/`pours`/`poured`); full original dumps are retained under
`D:\easyeda-presim-verify\artifacts\source-full\` for provenance. Total source
JSON is ~923KB instead of ~4.5MB; exact geometry used by the fixtures is
unchanged.

- `easyduck.presim.json` — open-source EasyDuck 2-layer board; 8
  high-confidence materialized-GND gap hints (runs 100.10–532.95mil after the
  5-offset width rule + connectivity-graph run merge; bottom GND fill has gaps
  under top runs; negative-fill control enabled) adjudicated by reviewer `85124`
  as `true-positive`.
- `waveform-example.presim.json` — EasyEDA Pro 4.1.97 official example
  waveform-conversion board copied to a D-drive session, saved + reloaded and
  freshly dumped; 13 medium-confidence return-path findings (the board's only
  GND pour is on layer 1, so top-layer signal runs have no adjacent layer-2 GND
  reference in the geometry model) adjudicated by reviewer `85124` as
  `accepted-feature`; `clearThresholdMil` recalibrated to 1500 for merged runs
  (max 1468.39mil). Negative-fill control disabled because all top-layer signal
  nets are already flagged.
- `openemg4-afe.presim.json` (`openemg4-afe.source.json`, native 4-layer AFE
  board from `makoshan/OpenEMG` @ `ac3a4a08`; 2239 tracks, 234 vias, 14 pours)
  — 37 high-confidence `return-path-risk` findings after recalibration,
  adjudicated by reviewer `85124` as `accepted-feature` (low-frequency analog
  channels over the intentional AGND/GND partition + layer15 routing
  fragmentation; the former `DRDY#`/`BIAS_DRV1` artifacts were eliminated by
  the 5-offset width rule). `clearThresholdMil` recalibrated to 1100 (max
  1073.28mil); negative-fill control enabled.
- `openemg-strapa-fpc.presim.json` (`openemg-strapa-fpc.source.json`, native
  2-layer OpenEMG Strap FPC A board, 545 tracks, 42 copper arcs, 186 vias;
  `declaredPairs` for CH2/4/5/6/7/8) — 17 high `return-path-risk` + 12 medium
  `critical-net-length` findings (29 total), all adjudicated `accepted-feature`
  by reviewer `85124`. Arc sweeps (signed 45/90/180°) were verified against a
  fresh live re-dump after hot-reloading the fixed connector; `routedLengthMil`
  and old-rule/live findings match exactly. `clearThresholdMil=1200`,
  negative-fill control enabled.
- `easyduck-adjacent-coplanar.presim.json` — signed mode-specific baseline for
  the opt-in coplanar model (2 high `true-positive` findings; see above).
- `openemg4-afe-nearest-plane.presim.json` — signed mode-specific baseline for
  the opt-in through-void model (27 high `accepted-feature` findings; see
  above).
- `openemg4-afe-nearest-plane-agnd-domains.presim.json` — signed mode-specific
  domain baseline (`EL_CH*`/`BIAS_DRV*` -> AGND; 28 high `accepted-feature`
  findings; see above).
- `REVIEW.md` records the 144 human-confirmed findings and review notes
  (87 default + 57 mode-specific).

- Real-board `netReferenceDomains` comparison (OpenEMG4 AFE, wildcard
  `EL_CH*`/`BIAS_DRV*` -> AGND) is recorded at
  `D:\easyeda-presim-verify\artifacts\net-reference-domains-comparison.md` /
  `.json`; the signed domain fixture above passed exact baseline,
  clear-threshold and negative-fill checks. Default `adjacent` remains
  unchanged; 144 signed findings total (87 default + 57 mode-specific).

## Live verification evidence

Live verification on 2026-12-26 used EasyEDA Pro 4.1.97.04b092ac, connector
1.27.0, and a daemon built from current source under `D:\easyeda-presim-verify`:

- 2-layer `project2` (waveform example copy): exact materialized fill path
  (`coverageSource=materialized-fill-polygons+plane-layers`,
  `coverageModel=exact-interval-intersection`, `gndFillLayers=[1]`), save+reload
  stability, `--pre-sim=false` leaving DFM summary/passed unchanged, and live
  `--pre-sim-config` generating a declared clock finding for `VO1` from
  `pcb.report` length.
- 4-layer `project4` (same example copy with `pcb stackup set --layers 4`,
  inner GND pour on layer 15 via `pcb pour-fit`, and two added vias: `VO1`
  signal via + `GND` via): after save + doc reload, dump shows 4 copper layers
  `[1,15,16,2]`, 98 tracks, 2 vias, GND pours on layers 1 and 15, materialized
  fills 74 + 75. Live `pcb check` showed `coverageSource=materialized-fill-
  polygons+plane-layers`, `coverageModel=exact-interval-intersection`,
  `gndFillLayers=[1,15]`, no fallback limitation, and 1 high-confidence
  return-path finding (`VO2`, exact 100.0mil run). A live config validated
  `maxVias:0` on `VO1` (1 via over budget), `diff_pair` + `pairWith` on
  `$1N10436`/`$1N13327` (`pairSource=declared-pairWith`), and `high_current` +
  `currentA:2` on `$1N14821` (`requiredWidthSource=currentA-ipc2221`, outer
  30.76mil / inner 80.03mil).
- Native open-source re-validation (final exact-geometry build; imported
  via `easyeda project import`, never vendored): AgentPad S3 Rev2 native
  4-layer board (621 vias; 85 return-path hints = 4 high + 81 medium),
  OpenEMG 4-layer AFE board (234 vias; 20 return-path hints originally, now
  37 after 5-offset width + graph-merge recalibration, human-confirmed as
  `openemg4-afe.presim.json`), and
  OpenEMG Strap FPC A 2-layer arc/via board (42 copper arcs, 186 vias; 17
  high return-path + 12 declared medium critical-net-length findings = 29,
  human-confirmed as `openemg-strapa-fpc.presim.json`; fresh live re-dump after
  hot-reloading the fixed connector matched the fixture source arc angles and
  findings; `routedLengthMil` matches line+arc length, proving live arc
  coverage), and
  OpenEMG 6-layer mainboard (blind PLANE layers 15/17; per-layer degradation
  produced 32 medium return-path hints from layer 2 with
  `blindPlaneSkippedPaths`/`blindPlaneSkippedLayers` evidence and a
  limitation while other known reference layers stayed checked).
  Save+reload passed with no limitation on the 4-layer/arc boards;
  `--pre-sim=false` left DFM summary/passed unchanged. Large materialized
  fills (>=2048 edges) use a 64x64 edge-grid + winding index with per-segment
  local-transform reuse (AgentPad 743k fill edges: ~54ms vs ~3.0s before).
  Host note: `pcb dump --include-copper`
  precise arcAngle differs on 4.1.97 after `toAsync().reset()`; `pcb check`
  reads correct raw arc sweep angles through non-precise `pcb.line.list`.
- Evidence is retained under `D:\easyeda-presim-verify\artifacts\` and the
  environment README at `D:\easyeda-presim-verify\README.md`.

## Adding a real board fixture

1. Capture an open-source board with copper from EasyEDA:
   `easyeda pcb dump --project <name> --include-copper --out <path>.json`
   (see `internal/app/testdata/boards/README.md` for the same public-source
   rule).
2. Place the dump in a stable location and add `<name>.presim.json` here with
   the observed findings. Run:
   `go test ./internal/app -run TestPresimCalibrationFixtures -v`
3. Have a human review every finding, set `verdict`/`note`/`reviewer` and change
   `reviewStatus` to `human-confirmed` (or keep `pending-human` and report the
   gap honestly). Automated suggestions in `REVIEW.md` are not a signature.

## Live EasyEDA verification protocol

When a live session is available:

1. `easyeda health` — record the matching window id/project and confirm the PCB
   document is active/foreground.
2. On a test board, run the existing saved/reloaded flow, then:
   `easyeda pcb check --json --spec <spec.json>`.
3. Confirm:
   - default `preSim.enabled=true`, `includeNameHeuristics=false`;
   - on a board with a GND pour boundary, `preSim.limitations` contains no
     `pcb.poured.list unavailable` / `no poured array`;
   - `return-path-risk` evidence has
     `coverageSource=materialized-fill-polygons+plane-layers` and
     `coverageModel=exact-interval-intersection` when materialized fills are
     readable (not `layer-presence-fallback`);
   - with `--pre-sim-all` name-heuristic findings appear and remain INFO;
   - `passed`/`--strict` and DFM summary are unchanged by pre-sim findings.
4. For a 4-layer board with materialized fills, confirm
   `stackupOrderTopToBottom`, `gndFillLayers`/`gndPlaneLayers`, `viaCount` and
   the exact `maxUncoveredRunMil`; save + reload and re-read before accepting.
