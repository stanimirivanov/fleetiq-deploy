# H6 · Manifest refusal and restoration

stanimirivanov/fleetiq-deploy · FleetIQ deployment owner · Development · offline reporting

Tested `085c97af4cdb43fe1ed15e89d12241d30296a93c` against [this inventory](record.json). [Replay and profile limits](README.md).

Canceled evidence must withhold all states and the receipt. A full rerun must restore nine states and a receipt.

| Scenario | Exit | package | TestH4 | TestH4/canceled | TestH4/restored | Verdict |
|---|---|---|---|---|---|---|
| complete | 0 | pass | pass | pass | pass | **pass** |
| fault | 1 | fail | fail | fail | pass | **fail** |
| unavailable | 0 | pass | pass | absent | pass | **blocked** |
| restored | 0 | pass | pass | pass | pass | **pass** |

A premature in-memory receipt triggered the canceled child. The restored child still passed. Filtering out the canceled child left a passing parent and restored child.

**Retry.** Remove the injection and filter. Repeat both children using the original locked files.

**Still open.** The ten-group catalogue check passed. Installed native checks, full-scope routing and qualification remain separate. Keep simulator #123 isolated.
