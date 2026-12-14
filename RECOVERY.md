# Back up and restore Wisp

[Русский](RECOVERY.ru.md) · Wisp 1.0.0-beta

The administrator profile and server need separate encrypted backups. Refresh both after granting or revoking access. Store the archives off the server and keep their passphrases separately.

> [!WARNING]
> Restoring an old server snapshot can restore access for a revoked device. Keep the replacement server isolated until you reconcile device records and test access.

## 1. Transfer an administrator profile

Receive any pending mailbox messages and let outgoing transfers finish. Quit Wisp from the tray. Under the same Windows account, open PowerShell in the extracted Windows ZIP next to the recovery executable. If you built from source, use the `build\bin` directory. Replace `E:\Backup` with an existing protected directory.

~~~powershell
.\Wisp-Recovery-1.0.0-beta.exe backup E:\Backup\admin.wisp
Get-FileHash -Algorithm SHA256 E:\Backup\admin.wisp
~~~

Use a unique, random passphrase of at least 16 characters when prompted. The tool uses scrypt and AES-GCM and refuses to overwrite an existing archive. The backup includes the administrator identity, signing key, VPN profile, device and revocation records, known keys, issued attestations and available group and channel records.

On the destination computer, verify the hash using a trusted copy. Restore **before launching the client for the first time**.

~~~powershell
.\Wisp-Recovery-1.0.0-beta.exe restore E:\Backup\admin.wisp
~~~

The tool refuses to restore over an existing `%APPDATA%\Wisp` directory. It verifies the archive and administrator role, then protects the restored secrets under the destination Windows account.

- The original computer still has administrator authority while its keys remain there. Keep the old profile offline. If you suspect compromise, plan a new root of trust and re-enrollment. This beta cannot rotate the root automatically.
- History, attachments, outgoing queues, private mailbox prekeys, event logs, SSH passwords and known SSH hosts are excluded. Verify the SSH fingerprint independently on the new computer. Some pending messages may become unreadable if the original device is lost.
- Before switching profiles, isolate the mailbox and retire the old device's published prekeys. The server restore procedure below excludes every old prekey pool.

## 2. Take a Linux server snapshot

Copy `scripts/server_recovery.py` from the source tree or Windows ZIP to the server, preserving its `scripts` directory. Run the following from the parent of that directory as root in a protected console. You need Python 3.9+, GnuPG 2 with pinentry and systemd.

Pause enrollment, revocations, server updates and mailbox delivery. Ensure there is enough space and keep the destination outside the directories being backed up. Skip the service commands if the mailbox is absent.

~~~sh
umask 077
export GPG_TTY=$(tty)
systemctl stop wisp-relay
python3 scripts/server_recovery.py backup /root/wisp-server.tar.gpg
systemctl start wisp-relay
systemctl is-active wisp-relay
sha256sum /root/wisp-server.tar.gpg
~~~

Check that the service restarted even if backup failed. Keep the expected digest in a trusted location. The archive contains the tunnel configuration, `/root/awg`, device records, mailbox data and systemd unit with overrides. It may include private keys for legacy client profiles. One-time prekey pools are excluded to avoid reuse after rollback. Clients replenish them after reconnecting.

Back up binaries, OS configuration, network rules and TLS keys outside these directories separately.

## 3. Restore the server in isolation

1. Verify the digest and prepare a compatible host with AmneziaWG, the correct relay binary and a `wisp-relay` service account. Block client UDP and public HTTPS access. Keep administrative SSH available through a separate channel.
2. Choose a destination that does not exist. The script checks paths and rejects links. It decrypts into a separate staging directory for review and leaves the running configuration untouched.

~~~sh
python3 scripts/server_recovery.py restore /root/wisp-server.tar.gpg /root/wisp-restored
~~~

3. Review the AWG configuration, PostUp rules, management scripts, systemd unit and overrides before moving files into place with services stopped. Verify the scripts before restoring execute permissions. Restore the TLS certificate and service access to its key if necessary.

| Path | Ownership and permissions |
| --- | --- |
| `awg0.conf` and secrets | Root, `0600` |
| `/var/lib/wisp-relay` | Relay service account, `0700` |
| `/var/lib/wisp-devices` | Root, `0755` for the directory and `0644` for status records |

4. Run `systemctl daemon-reload` and start `awg-quick@awg0` while isolated. From the administrator computer with the **most recent device register**, reapply revocations over SSH. A snapshot taken before a device was enrolled may lack its profile. Check legacy keys and addresses manually.
5. Reconcile active tunnel keys and mailbox statuses with the current employee list. Keep the host isolated if records are missing or disagree. Start the mailbox in the restricted environment. Test that a revoked device cannot use either transport and an authorized device can still connect.
6. Verify fresh prekey publication and delivery with test clients before reopening network access. Restrict access to the staging directory because it contains decrypted secrets.

## 4. Rehearse before deployment

Use test data on two employee computers, one administrator computer and a dedicated server. Check profile migration, SSH verification, revoking one of two devices, revoking both, rolling back a server snapshot and reapplying revocations. Test interrupted transfers, existing VPNs, unavailable UDP, HTTPS fallback, queue recovery and offline acknowledgements. Verify Windows installation, upgrades, tray exit and uninstall under a separate account.

This beta is unsigned. Review your organization's signing requirements and complete independent security testing before using sensitive data.
