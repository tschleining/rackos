# Administrator Password Blocklist

## Source

The common-password dataset is derived from the Xato password corpus published by Mark Burnett in 2015 and distributed through the SecLists project.

- Upstream repository: https://github.com/danielmiessler/SecLists
- Upstream revision: `2e3e92569043d24297ca6c35070078e5cf41651e`
- Upstream file: `Passwords/Common-Credentials/xato-net-10-million-passwords-100000.txt`
- Local file: `common-passwords.txt`
- Source line count: 100,000
- SecLists license: MIT

The accompanying upstream LICENSE file is retained alongside the dataset.

## Purpose

RackOS uses this dataset to reject common passwords during administrator initialization and password replacement.

The dataset contains password candidates only. RackOS does not import associated usernames, account identifiers, or other breach records.

## Integration

The dataset is embedded into the Go executable at compile time.

Password validation requires no external service, network connection, or runtime dataset download.

Comparisons are case-insensitive and operate on the entire prospective password after trimming surrounding whitespace for blocklist comparison.

The actual password retains its original case and whitespace, subject to the existing Unicode normalization policy.

RackOS also maintains a supplemental list of predictable administrator passwords and application-specific password candidates.

## Maintenance

Dataset updates must be reviewed and pinned to a specific upstream revision.

When updating the dataset:

1. Review source provenance and licensing.
2. Verify the downloaded file integrity.
3. Update the recorded upstream revision.
4. Update the dataset coverage tests.
5. Run the complete authentication regression suite.
6. Preserve applicable license notices in distributed software.

The blocklist is not a comprehensive compromised-password database. Absence from the list does not establish that a password is strong or has never been compromised.

Existing administrator credentials remain verifiable even if a later blocklist update prohibits their use as newly selected passwords.

## Reference

NIST SP 800-63B-4: https://pages.nist.gov/800-63-4/sp800-63b.html