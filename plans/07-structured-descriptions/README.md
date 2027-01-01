# 07. Structured job descriptions

Keep one ordered list of headings, paragraphs and bullets. Save it as `job_postings.structured_description` with the extraction source. Derive `formatted_description` from the same blocks so existing workers still read plain text. The React detail view renders those blocks as text using sample jobs. Connecting the live jobs API is separate.

## What worked

The browser tries scoped job markup first, a single JobPosting JSON-LD description next, then main content with job-related language. Scoped markup must contain at least half as much text as the metadata. The last fallback strips forms and stops at common application or related-job headings. Very short descriptions may be missed. No LLM calls or new service.

| One browser pass | Random 50 | Additional 50 |
| --- | ---: | ---: |
| Scoped HTML | 31 | 36 |
| JSON-LD | 6 | 5 |
| General content | 4 | 1 |
| **Returned text** | **41** | **42** |
| With a heading or bullet | 40 | 41 |
| With both | 37 | 40 |
| No usable text | 6 | 3 |
| DNS error / timeout | 1 / 2 | 5 / 0 |

[Results by URL index](results.csv) record the third live pass. The first returned 39 and 40. Results vary with timing and access checks. These are extraction counts, not accuracy scores. Inspection caught related listings on Amazon, application fields, and flattened Workday lists. Two ClearCompany navigation links were filtered after this run. Dayforce and Citadel returned only paragraphs. All five sampled iCIMS hosts failed DNS, so their markup remains unverified.

[Sample](sample.json) indices 0–49 were drawn with Python random.Random(701) from 9,253 sorted unique HTTPS URLs marked active and visible in the two SimplifyJobs feeds. Indices 50–99 use the same generator without repeats, drawing 6 Lever, 6 SmartRecruiters, 5 Oracle, 5 iCIMS, 6 Greenhouse, 6 Ashby and 16 other hosts. The second group tests coverage, not overall prevalence.

## Follow-up on 50 different postings

[Second random sample](followup.json) uses seed 702 on the same sorted feed snapshot after excluding the first 100 URLs. [Results](followup.csv) use the final parser on the second browser capture. To repeat the live test, substitute followup.json for sample.json below.

| Same 50 URLs | Before | Revised |
| --- | ---: | ---: |
| Returned text | 37 | 39 |
| Heading or bullet | 32 | 39 |
| Both | 28 | 37 |

- Compare rows 28 and 43. Meta placed responsibilities and qualifications outside the introduction. Reading those JSON-LD fields recovered 15 and 16 list items. Eightfold used Markdown markers (17, 24, 26). Workable linked to an application form (2). Roblox used a custom rich-text container (25).
- Five hosts failed DNS, two timed out and four showed no usable posting. This included a missing page and login screens. Live timing varied, especially on Workday.
- Replaying 139 earlier HTML captures, including static and rendered versions, preserved all 83 earlier nonempty results. This checks coverage only. It cannot prove that every paragraph survived.

## Reproduce

Run from the repository root with CHROME_BIN set. Use a fresh directory for the extracted JSON. The live test reports missing pages in its logs. The deterministic tests assert exact content and order.

```sh
export JOB_SAMPLE_OUTPUT="$(mktemp -d)"
JOB_SAMPLE="$PWD/plans/07-structured-descriptions/sample.json" \
  go test -count=1 -v ./internal/job_posting_description_fetcher -run TestLiveSample
```

Set FETCHER_TEST_DSN to an isolated PostgreSQL database for the queue and browser lifecycle test. A failed fetch leaves both columns null for new jobs. Retries wait five and ten minutes. After three failures the queue row stays failed until manually requeued. Existing descriptions are unchanged.

**Deployment order** — apply Plan 06 migration 19 before 20 or renumber before release. Applying 20 alone advances the migration version past 19. The down migration discards the structured column and requeues failed jobs.
