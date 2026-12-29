# Warranty Claim & Dead-Part Return Reconciler

A free, single-binary tool for **authorized service centres (ASCs)** doing in-warranty
repairs for appliance, electronics and HVAC OEMs. It logs every warranty job, matches
each OEM settlement and credit note against what was claimed, tracks the defective parts
owed back to the distributor, and puts short-paid, rejected, ageing and unclaimed jobs
on one recovery worklist — so money that would silently erode gets chased instead.

Part of [Open MSME](https://sreenivas-sadhu-prabhakara.github.io/openmsme/), open-source
tools for micro and small businesses in India and the Philippines.

## What it does

- **Logs each in-warranty repair** — model/serial, defect, repair date, the labour and
  parts claimed from the OEM, the currency and the tax regime, and whether a defective
  part (core/RMA) is owed back to the distributor.
- **Records the claim's life as dated events** — claim raised (with OEM claim ID), part
  dispatched, distributor acknowledgement, OEM settlement (full / short / rejected), and
  any credit note issued.
- **Reconciles claimed against settled** to exact minor units (paise/centavos), giving
  the shortfall on a short-paid claim and putting the whole amount at risk on a rejected one.
- **Builds a recovery worklist**, worst first, of everything still to recover or act on —
  including repairs never claimed and claims never answered — each flagged with the rule
  or obligation behind it.
- **Tracks the dead part**: a claim the OEM has settled while the core sits unreturned is
  flagged as a liability; dispatched-but-unacknowledged cores are flagged too.
- **Watches the GST credit-note limit** for Indian GST jobs and warns when it is near or past.

All data stays in one local JSON file. **No outbound network call of any kind** — no
account, no telemetry, no connection to any OEM or government portal.

## Who it's for

ASCs in **India** and the **Philippines** that carry the OEM's cash-flow on their own
books between the repair and the reimbursement, and that get debited for cores they
cannot prove they returned.

## The named rules it implements

| Rule | What the tool does | Source | Dated |
|------|--------------------|--------|-------|
| **CGST s.34(2)** — a credit note must be declared by 30 November following the end of the financial year of the supply, or the annual-return date if earlier, to reduce output tax | Computes the 30 November limit per Indian GST job from the repair date's financial year (FY = 1 Apr–31 Mar); flags it near or passed | [CBIC — CGST s.34](https://taxinformation.cbic.gov.in/content/html/tax_repository/gst/acts/2017_CGST_act/active/chapter7/section34_v1.00.html) | provision effective 2022-10-01; verified against `law_check` 2026-12-22 |
| **Finance Act 2026 / Notification 03/2026-CT** — from 1 Nov 2026 a post-sale-discount credit note needs no prior agreement, but the supplier cannot reduce tax until the registered buyer reverses the matching ITC (s.34 read with s.15(3)(b)) | Tracks whether a credit note is a GST credit note and whether the OEM has reversed the ITC; warns while it has not | [57th GST Council summary (Dhruva)](https://www.dhruvaadvisors.com/wp-content/uploads/2026/11/57th-GST-Council-Meeting.pdf); [SCC Online note](https://www.scconline.com/blog/post/2026/10/27/cgst-amendments-finance-act-2026-effective-1-november/) | effective 2026-11-01; verified against `law_check` 2026-12-22 |
| **OEM warranty / RMA terms** — a replaced defective part must be returned to the distributor or the ASC is debited | Treats the core return as a tracked per-job obligation (pending → dispatched → acknowledged); flags an unreturned core on a settled claim. Not a statute — the tool asserts no legal rule here | the OEM's own warranty/RMA agreement | per-OEM; confirm yours |
| **Ageing threshold** (default 45 days) | Moves an unanswered claim onto the worklist as "ageing" | this tool's own convention, not an OEM-published figure | editable |

The tool computes **no GST rate** and asserts no Philippine tax deadline (Philippine VAT
treatment of warranty replacements was outside `law_check` and was not verified). Confirm
the GST rate, your annual-return filing date, and all OEM terms yourself.

## Install and run

One binary, nothing outside the Go standard library. With Go 1.25 or later:

```sh
go build -o warranty-claim-dead-part-return .
./warranty-claim-dead-part-return
# or: go run .
# options:
./warranty-claim-dead-part-return -addr 127.0.0.1:8137 -data ~/warranty.json
# tests:
go test ./...
```

Then open <http://127.0.0.1:8080/>. It binds to loopback only unless you change `-addr`.

## How the ledger protects you

The ledger is **append-only**: no edit, no delete, no back-dating. A correction is a new
entry that supersedes the original, which stays visible and struck through. Balances and
the worklist are **derived by replaying the entries**, never stored, so a total cannot
drift from the events behind it and a late correction gives the same answer as one made
in order. Each entry is **SHA-256 hash-chained** to the one before it under a versioned
canonical form (`warranty-entry-v1`); the *Check the ledger is intact* operation re-walks
the chain and names the exact entry if any has been altered since it was recorded.

## Scope and accuracy — what it does NOT do

- **It knows only what you log.** A repair never entered, or a settlement never recorded,
  cannot appear. The worklist reconciles your own records, not the OEM's portal. An empty
  worklist means "nothing outstanding in this ledger", never "nothing outstanding".
- **It is not an OEM claim portal** and submits nothing; it files no claims and contacts
  no OEM or government system. Claim IDs and credit-note numbers are for your own matching.
- **Its CSV exports use this tool's own columns**, not a prescribed statutory form or an
  OEM claim-upload format. Map them to what your OEM requires before filing.
- **It computes no tax rate** and no Philippine deadline, and asserts no OEM warranty rule.
- It is a reconciliation aid, not legal, tax or accounting advice. Confirm every deadline,
  rate and OEM term with the authority or OEM named before acting.

## License

MIT. See [LICENSE](LICENSE).
