<p align="center">
  <img src="frontend/public/mascot_happy.png" width="92" alt="Wisp">
</p>

<h1 align="center">Wisp</h1>

<p align="center">
  <strong>A self-hosted team messenger with a live network map</strong><br>
  Windows x64 &nbsp;·&nbsp; 1.0.0-beta &nbsp;·&nbsp; Linux server &nbsp;·&nbsp; 6 languages
</p>

<p align="center">
  <a href="https://github.com/Igor-Shelloff/wisp/releases/download/v1.0.0-beta/Wisp-1.0.0-beta-setup.exe"><strong>Install Wisp</strong></a> &nbsp;·&nbsp;
  <a href="https://github.com/Igor-Shelloff/wisp/releases/download/v1.0.0-beta/Wisp-1.0.0-beta.exe"><strong>Standalone EXE</strong></a> &nbsp;·&nbsp;
  <a href="https://github.com/Igor-Shelloff/wisp/releases/tag/v1.0.0-beta">All downloads</a> &nbsp;·&nbsp;
  <a href="README.ru.md">Русский</a>
</p>

Wisp puts people, groups and announcement channels on one map. Click a teammate to start an encrypted conversation, open a channel to see who publishes there, or switch to a searchable list. Your organization runs the server and approves each device.

![The Wisp desktop client showing a channel, two colleagues and an image conversation with reactions](docs/images/chat-en.png)

> [!IMPORTANT]
> **First public beta.** Use a separate test environment and sample data. The Windows builds are unsigned. The messaging protocol has not had an independent security audit. Read the [security policy](SECURITY.md) before deployment.

## Download for Windows

| Choose | What you get |
| --- | --- |
| [Installer](https://github.com/Igor-Shelloff/wisp/releases/download/v1.0.0-beta/Wisp-1.0.0-beta-setup.exe) | Installs Wisp for the current Windows user and creates a Start menu shortcut. |
| [Standalone EXE](https://github.com/Igor-Shelloff/wisp/releases/download/v1.0.0-beta/Wisp-1.0.0-beta.exe) | Runs immediately without installation. Uses the same local profile as the installed client. |
| [Windows ZIP](https://github.com/Igor-Shelloff/wisp/releases/download/v1.0.0-beta/Wisp-1.0.0-beta-windows-x64.zip) | Includes the standalone client, administrator recovery tool, server backup script and recovery guides. |

All three options require Windows x64 and [Microsoft Edge WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/). The desktop client is available in English, Russian, German, Spanish, French and Brazilian Portuguese. The installer and some diagnostic messages use English or Russian.

<details>
<summary><strong>Verify the download and update an existing client</strong></summary>

Download the [EXE checksums](https://github.com/Igor-Shelloff/wisp/releases/download/v1.0.0-beta/Wisp-1.0.0-beta-SHA256.txt) or the [ZIP checksum](https://github.com/Igor-Shelloff/wisp/releases/download/v1.0.0-beta/Wisp-1.0.0-beta-windows-x64.zip.sha256). Open PowerShell in your Downloads folder. Substitute your filename if you chose a different package.

~~~powershell
Get-FileHash -Algorithm SHA256 .\Wisp-1.0.0-beta.exe | Format-List
~~~

Compare the full hash with the matching line in a trusted copy of the checksum list. Stop if they differ. Matching hashes do not establish who published the file. If your organization blocks unsigned programs, contact your administrator.

Choose **Quit** from the tray before replacing a client. Back up `%APPDATA%\Wisp` with Wisp closed. The profile belongs to your Windows account. Moving the EXE does not move your conversations or keys. For a server upgrade, [back up the administrator and server separately](RECOVERY.md), update the mailbox from the administrator client, then reconnect each updated device to publish fresh keys.

</details>

## A first conversation

**Joining a team?** Ask your administrator for an invitation. On the computer you will use for Wisp, choose **I have an invite**, paste the invitation and create your device request. You can also create a request without an invitation.

| Step | Who acts | What to do |
| --- | --- | --- |
| 1 · Invite | Administrator | In **Invite**, leave the request field empty to generate a `WISP-INVITE-1` code. It lasts 24 hours and grants no access by itself. |
| 2 · Request | Member | Send `WISP-REQUEST-1` to the administrator through a trusted channel. The private VPN key stays on your computer. |
| 3 · Approve | Administrator | Confirm the person's identity, paste the request, choose the employee and approve via SSH within 15 minutes while any invitation is valid. |
| 4 · Connect | Member | Apply `WISP-GRANT-1` on the original computer. Open a contact on the map and compare security codes over a separate channel. |

**Running your own server?** Start with a dedicated Linux host and choose **Set up my own server**. Check the SSH fingerprint in your hosting console before confirming it in Wisp.

<details>
<summary><strong>Server requirements, mailbox and optional HTTPS fallback</strong></summary>

Use a Linux server with systemd, Python 3, AmneziaWG support and SSH access with privileges to configure networking. Enrollment requires Python 3 through sudo without a second password prompt. Deployment changes `awg0`, network rules and services and uses an IPv4 /24 subnet. Allow SSH for administration and inbound UDP on the chosen AmneziaWG port.

Enter the server address, SSH details and your display name. Deploy, connect and install the optional mailbox from the server settings. The client includes Linux amd64 and arm64 mailbox binaries. Keep the plain HTTP listener private to the tunnel.

For HTTPS fallback, provision a valid TLS certificate, allow the chosen TCP port and give the service account read access to the certificate chain and key. Use the actual tunnel listener from your unit. A sample systemd override for `wisp-relay.service` follows.

~~~ini
[Service]
ExecStart=
ExecStart=/usr/local/bin/wisp-relay --listen 10.9.9.1:51822 --data /var/lib/wisp-relay --https-listen :8443 --tls-cert /etc/wisp/tls/fullchain.pem --tls-key /etc/wisp/tls/key.pem
~~~

Run `systemctl daemon-reload` and `systemctl restart wisp-relay`. Save the HTTPS origin, for example `https://mail.example.org:8443`, before issuing grants. Existing devices do not receive it automatically. The public listener requires TLS 1.3, a signed request and an active device record.

</details>

## Working together

| Task | How Wisp handles it |
| --- | --- |
| Find a conversation | Filter or page through the map, switch to the list or press **Ctrl+K** to search local messages and filenames by author and date. |
| Coordinate a group | Add up to 50 members. Set an expiry time for a guest's membership in that group. |
| Publish an announcement | Delegate editors, request acknowledgements and see which devices have responded. An acknowledgement records a user action. |
| Discuss a file | Check recipients and key status before sending. Reply, react, pin a message locally or zoom into an image. |
| Stay available | Minimize to the tray and receive grouped notifications. Sender and message previews are hidden by default. Choose mentions only or mute a chat. |

## Delivery and privacy

**Already using a VPN?** Wisp runs its AmneziaWG tunnel inside the client. It leaves the system VPN and routing table alone. Your existing network still needs to allow traffic to the server. An HTTPS mailbox fallback can help when the tunnel is unavailable. Peer discovery and direct transfers still require the tunnel.

| Delivery path | File limit | When it is used |
| --- | --- | --- |
| Direct conversation | 4 GiB | Both devices are reachable through the tunnel. |
| Personal mailbox | 25 MiB | The recipient is offline or direct delivery fails. Undelivered encrypted messages normally expire after 30 days. |
| Groups and channels | 10 MiB | The client checks the selected audience before sending. |

While disconnected, messages for known contacts wait locally. After reconnection, Wisp tries direct delivery first. The client distinguishes queued, accepted by the server, saved on the destination device and read states. Manual disconnect pauses delivery.

<details>
<summary><strong>What the server can see and what revocation does</strong></summary>

Message content is end-to-end encrypted. The server sees metadata such as identifiers, times and envelope sizes. New mailbox messages use HPKE with signed one-time recipient public keys. Some receipts still use an earlier format. Wisp does not implement Double Ratchet.

Windows DPAPI protects local secrets, message bodies and managed attachment blocks. Some database metadata is readable. Software running as the same Windows user can access user data.

An administrator can revoke a single device or all devices belonging to an employee. Verify the resulting device list and remove former members from groups and channel roles. Old shared VPN profiles are revoked together. Revocation cannot erase saved files, screenshots or backups. Restore servers in isolation and reapply revocations before accepting traffic.

</details>

## For developers

Wisp uses **Go**, **Wails**, **Svelte**, **TypeScript** and **SQLite**. The Linux service and Windows client build from the same repository. The next priorities are multi-device field tests, restore drills and independent protocol review.

[Build and test](CONTRIBUTING.md) · [Changes](CHANGELOG.md) · [Recovery](RECOVERY.md) · [Report a security issue](SECURITY.md)

## License

Created by **[Igor Shilov](https://github.com/Igor-Shelloff)**. The [Wisp Source Available License 1.0](LICENSE) permits internal business use, modification and free redistribution under the same terms with attribution. Sales, paid hosting and distribution in paid products require separate written permission. See [third-party notices](THIRD_PARTY_NOTICES.txt) for dependencies.
