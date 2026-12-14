# Security policy

Wisp 1.0.0-beta is a preview for evaluation. Please test with non-sensitive data on a separate server. The protocol and implementation have not had an independent security audit. Security fixes target the latest public beta.

## Reporting a concern

Use **Security → Report a vulnerability** in this repository. If the private form is unavailable, ask the maintainer to enable private reporting without posting technical details in a public issue. Include the Wisp version, OS, expected behavior and a minimal reproduction with dummy accounts. Give the maintainer time to assess and address the issue before public disclosure.

Never post credentials, invitation or grant codes, real device requests, private keys, diagnostic logs, database files, backups or screenshots of a live network. Check reports for names, addresses and message content before sharing.

## What to verify

- **Enrollment.** Verify the server SSH fingerprint independently. Confirm each requester's identity through a trusted channel. For sensitive conversations, compare both identity codes in person or over an independent channel. Investigate changed keys before sending. A compromised administrator can approve devices and attest identities.
- **Delivery.** Messages use end-to-end encryption. For new mailbox messages, clients use signed one-time recipient public keys and HPKE. Some receipts use a previous envelope format. Wisp does not implement the Double Ratchet algorithm. The server sees metadata such as identifiers, time and envelope size. It can delay or discard traffic. Undelivered mailbox messages are normally retained for up to 30 days.
- **Endpoints.** Windows DPAPI protects local secrets, message bodies and managed attachment blocks. SQLite retains some metadata including times and flags. Software running as the same Windows user can access user data. Saved copies, legacy downloads, clipboard contents and notifications with previews can expose information.
- **Revocation.** Revoke lost devices and review the server device list. Remove former members from groups and channel roles. Revocation cannot erase existing local copies or backups. After restoring a backup, keep the server isolated while reapplying and verifying revocations. See the recovery guide in [English](RECOVERY.md) or [Russian](RECOVERY.ru.md).
- **Distribution.** The first public binaries are unsigned. Compare the SHA-256 digest with a copy obtained through a trusted channel. A compromised download page could replace both the file and its hash. Build from reviewed source if required by your organization. Never disable endpoint protection to run a beta.
