# Spreadsheet imports

Review and selectively save riders or drivers from a spreadsheet.

## Sub-features

- `participants-csv`, `drivers-csv` CSV mapping, row validation and selective commit.
- `participants-xlsx`, `drivers-xlsx` Workbook and sheet selection.
- `participants-pages`, `drivers-pages` Paged review, polling and cancellation.
- `import-http` HTTP import lifecycle and replay.

## How to get to it (user POV)

Open Import on Participants or Drivers. The spreadsheet summary collapses and resumes the panel. The upload form accepts CSV and XLSX.

## Driving it with Playwright

Preconditions: Run `.cursor/skills/verify-ride-home-router/verify` from the repo root with the [indexed roles](README.md). Use the fresh seed and the suite order.

- `participants-csv`, `drivers-csv` Upload, cancel and retry. Ignore Name to trigger required mapping, then correct it. Inspect the invalid address row. Deselect all, require disabled commit, select one and save. Choose Done and search after reload. Only the selected row exists.
- `participants-xlsx`, `drivers-xlsx` Choose Roster from a two-sheet workbook. Run the same review and commit checks. Driver rows include Passenger capacity.
- `participants-pages`, `drivers-pages` Reject an empty file. Upload 51 rows, collapse with the summary and reopen with Import, check polling and wait for geocoding. Deselect the first row, use Next and Previous, then cancel. Verify zero writes for the last row.
- `import-http` Upload via multipart to /api/v1/imports. Cancel and check 404. Upload again, map, read progress, select, commit, retry and check one stored participant.

## Gotchas

A fifth unfinished import gets 429. Cancel abandoned reviews or start a fresh run. A completed geocode before collapse cannot prove pausing an active job. Provider retry and outages need a provider that can fail.
