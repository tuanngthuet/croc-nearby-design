# BLE → Wi-Fi Direct audit (2026-11-27–28)

Scope: Linux BlueZ/NetworkManager and Android 13. BLE carries discovery and authenticated control; files use Wi-Fi Direct. Bluetooth Classic remains retired. Windows is deferred.

## Current implementation — 2026-11-28

- New Android↔Android physical evidence is recorded in [the OPPO/Redmi test report](ANDROID_PAIR_HARDWARE_TEST.md): Android 12 PBC API compatibility, one P2P initiator, six checksummed file transfers and a complete Unicode/empty-file/empty-directory SAF test. Linux-specific limitations below are not superseded by this result.

- Latest setup research and MTU/single-initiator changes: [open-source comparison and exact verification limits](OPEN_SOURCE_CONNECTION_SETUP_RESEARCH.md). New peers negotiate ATT-sized GATT frames via metadata + extended OPEN; old peers retain 20-byte framing. Linux hosting advertises an optional authenticated hint so Android waits for its invitation instead of issuing a competing Connect. Android-hosted fallback retains active connection. Polling and native NM P2P remain; notification and station-join backends are not implemented by this update.

- BLE Service Data v1 remains a private UUID plus a 10-byte version/flags/token payload; names are optional scan-response data. No file or Wi-Fi credentials are advertised.
- Wi-Fi Direct setup is **version 8**. Linux can negotiate Group Owner through NetworkManager and is preferred when it has its DHCP server; Android waits for a verified incoming invitation when the optional Linux initiator hint is present; the legacy active join path uses GO intent 0. Android↔Android and Linux↔Linux retain the receiver tie-break. Both installed apps must be updated together.
- The autonomous Android GO experiment and hard NetworkManager `LastSeen` freshness filter are removed. They caused incompatible invitation handling and rejection of a valid cached peer respectively. Linux still negotiates the actual link through the OS; TLS pins/exporter binding identify its data peer.
- Linux suspends only Croc's own advertising during an outgoing BLE control session. It stops discovery before Connect, and reobserves the same token once on a transient setup retry. Permission/capability errors and TLS identity failures are not retried as setup errors.
- A connection-first session now waits for confirmation on the new P2P socket before closing its BLE bootstrap. A regression fails on the old ordering and passes after the fix.
- UI separates LAN and BLE/Wi-Fi Direct and reports radio, permission, Location, capability and missing Linux DHCP prerequisites. Missing `dnsmasq` limits Linux hosting, while Android-hosted groups remain available.
- Linux includes an optional, narrowly scoped system D-Bus helper for an empty OS P2P/WPS device name. The UI reports a missing helper or empty name and offers setup; nonempty custom OS names are preserved.
- Hardware validation of the latest version is **in progress**. There is one Linux machine and one Android 13 phone; the owner confirmed no second endpoint. Do not claim Android↔Android or Linux↔Linux physical validation from software fixtures.

## Reference implementations

| Project | What the source actually implements | Implication for Croc |
| --- | --- | --- |
| [Google Nearby Connections](https://github.com/google/nearby/blob/main/connections/README.md) | Establishes an initial medium, exchanges supported media, then upgrades bandwidth. Its current README does not provide a ready Linux medium implementation. | Keep discovery, authenticated control and data upgrade distinct. |
| [rquickshare BLE advertiser](https://github.com/Martichou/rquickshare/blob/master/core_lib/src/hdl/blea.rs), inspected commit `378d8ae969941bee4bf60ad34ac9cf8bb7005eb7` | Compact Service Data beacon under FE2C, used to trigger nearby discovery. | Discover from advertisements rather than opening GATT for every list entry. Its LAN interoperability does not establish Linux/Android Wi-Fi Direct support. |
| [NearDrop protocol notes](https://github.com/grishka/NearDrop/blob/master/PROTOCOL.md) | Documents reverse engineered Wi-Fi LAN behavior and a BLE trigger. | Do not treat Nearby-compatible discovery as proof of P2P interoperability. |
| [KuickShare Wi-Fi upgrade](https://github.com/the-beper/KuickShare/blob/main/docs/wifi-direct.md), inspected commit `876733537b1351c045018eed17307f96c114f15c` | Experimental BLE-to-Wi-Fi upgrade, disabled by default. Android owns the group/hotspot and Linux joins as a regular Wi-Fi client; receiving can use LAN or a Linux hotspot. Old control remains until handover completes. | Linux P2P GO support is hardware-dependent. Avoid simultaneous GO negotiation and retain authenticated control during upgrade. Croc uses OS P2P negotiation, preferring Linux GO when its DHCP dependency is present; credential-based station joining would require a separate protocol/provider change. |

KuickShare's [advertiser](https://github.com/the-beper/KuickShare/blob/main/third_party/rqs_lib/src/hdl/ble_receiver/advertiser.rs) also accounts for the legacy advertising budget, registration recovery and backoff. Croc retains its own private UUID and protocol; it does not impersonate Google manufacturer IDs or implement Quick Share compatibility.

## Concrete findings and changes

1. Old discovery opened and closed GATT to read metadata repeatedly. Linux's probe timeout exceeded the peer TTL. The two central/peripheral roles competed with actual control connections. Discovery now decodes Service Data on both platforms; full JSON remains readable through GATT but is not polled for discovery.
2. Linux periodically read cached BlueZ objects, which could renew departed peers. Only actual ServiceData/RSSI events now renew presence. Sender and adapter are checked; malformed frames invalidate old metadata; cached objects seed decoding but cannot create observations.
3. On this machine, an HCI capture showed duplicate filtering enabled even with BlueZ `DuplicateData=true`. Linux now uses four-second scan windows, releasing only its own discovery session between windows. It pauses discovery during authenticated control/P2P. Another application's shared discovery session can affect the controller's behavior.
4. Android scan errors were not reflected in availability and rapid restarts risked OS throttling. Session state now reflects advertising/scanning callbacks, retries have cooldowns, and service-data filtering replaces service-UUID-list filtering.
5. LAN presence retains its ten-second expiry. BLE uses thirty seconds to accommodate duty cycling and observed controller gaps. Only received radio events renew that timer; no GATT/cache keepalive is used.
6. Advertised Wi-Fi Direct means protocol/hardware support. Radio-off, permissions and Location are local prerequisites checked separately and shown by the existing requirements UI. Turning a radio off must not permanently advertise an unsupported device.

7. A real repeat exposed an OS negotiation race, not a missing permission: Android's P2P state history records an incoming GO request moving `InactiveState → UserAuthorizingNegotiationRequestState` at 13:53:28.520; Croc's own `CONNECT` at 13:53:28.643 then returns `BUSY (2)`. Both peers previously activated immediately after the prepared barrier. A new authenticated `wifi_direct_activated` barrier waits for Android's outgoing connect request to be accepted **before** Linux activates NetworkManager. The [Android connect API](https://developer.android.com/reference/android/net/wifi/p2p/WifiP2pManager#connect(android.net.wifi.p2p.WifiP2pManager.Channel,android.net.wifi.p2p.WifiP2pConfig,android.net.wifi.p2p.WifiP2pManager.ActionListener)) distinguishes request initiation from group formation. This acknowledgement does not claim the group is formed; `Ready` still waits for IPv4. Android start/cancel/cleanup are serialized and cancellation callbacks are awaited.
8. The requirements UI now distinguishes partial BLE roles (`scan_only` / `advertise_only`) from full readiness. Partial roles remain usable for an already discovered peer; scan cooldown is shown without a retry button that would restart the cooldown.

## Croc legacy beacon v1

Private 128-bit Service Data UUID: `c0de0001-7b4a-48f9-9c2d-8f0a4b1e0101`.

| Offset | Bytes | Meaning |
| --- | --- | --- |
| 0 | 1 | Version `01` |
| 1 | 1 | Flags: bit 0 = Wi-Fi Direct supported; other bits reserved, rejected if set |
| 2 | 8 | Random discovery correlation token, rendered as 16 lowercase hex characters |

Flags AD structure (3 bytes) + Service Data header/UUID (18 bytes) + payload (10 bytes) = **31 bytes**. The optional device name goes in the scan response, not this payload. Android's API exposes the system Bluetooth name; names too long for its scan response are omitted. A custom Croc name is still available after authenticated control. No network credentials, IP address, file name or certificate is advertised.

The token is not an authentication key. The same token is used to merge LAN/BLE observations; TLS identity and bilateral SAS verification remain unchanged. Both installed apps must be upgraded together because old advertisements have no Service Data.

Budget and API constraints: [BlueZ Advertising API](https://bluez.readthedocs.io/en/latest/advertising-api/), [Android AdvertiseData.Builder](https://developer.android.com/reference/android/bluetooth/le/AdvertiseData.Builder). BlueZ reads advertising properties at registration. Changing exported properties alone does not update the beacon. [BlueZ discovery filter contract](https://github.com/bluez/bluez/blob/master/doc/org.bluez.Adapter.rst) describes DuplicateData; the capture is evidence of the actual controller behavior here, not a universal guarantee.

## Validation record

- Go discovery codec: golden vector, malformed/unknown format rejection, legacy 31-byte budget, correlation token format, round-trip fuzz target and distinct LAN/BLE expiry; race tests pass.
- Go BlueZ observer: real radio event renewal versus cache/Connected-only changes, foreign sender/adapter rejection and malformed update invalidation; race tests pass.
- Kotlin codec: same golden vector and invalid input cases; `:app:testDebugUnitTest` passes.
- Real Linux host: new GATT service and Service Data advertisement register successfully. The same test inside the development container is blocked by AppArmor; running the compiled binary directly on the host passes without changing system policy.
- Android release: builds and installs in place; GATT registration reports success. HCI capture confirms a 31-byte Croc advertisement with the exact v1 payload and a separate UTF-8 device-name response.
- Initial continuous-scan hardware checks deliberately failed: only one observation in thirty seconds, then gaps over ten seconds. These failures prompted scan windows and a BLE-specific expiry. They are retained in `new-app/test-results/beacon-*.log`.
- Core activation barrier: race tests pass for delayed preparation, delayed connect acceptance, activation rejection, transient negotiation failure, certificate mismatch, public-address rejection and group cleanup. Engine race tests also pass.
- Before the activation fix, the first two-way hardware round transferred correct data, but one negotiation required retry. The next repeat exposed the GO-request/Android-BUSY race. Separate early repeat assertions also incorrectly assumed scanning was immediately active during cooldown; the fixture now waits up to twelve seconds for full scan/advertising recovery.
- The final hardware harness enables `CROC_TEST_BIDIRECTIONAL_CONTROL`: Linux initiates the first GATT session, Android discovers the Linux Service Data beacon and initiates the return session. Both sides assert Wi-Fi Direct route, bytes, empty entries and payload SHA-256. Final result pending; a successful build or unit test is not evidence of stable hardware handover.

## Resume audit — 2026-11-28

- An isolated Android-initiated session passed: Android found Linux from Service Data, opened GATT, completed bilateral verification, negotiated Android as GO, and sent 65,553 bytes to Linux over the asserted `wifi_direct` route. SHA-256: `a37ef69ffcedc2c6dc34df72ebb10231cc1d2137b1cb1d826739d764877f8a4a`. The fixture includes a Unicode file name, empty file and empty directory (`resume-reverse-{host,device}.log`). This establishes the reverse role on this hardware, not repeated-session stability.
- The previous full role-reversal run timed out while opening Android GATT. Its connection wait was eight seconds; the isolated successful connection alone took over five seconds. Android now allows thirty seconds to establish the bearer and twelve seconds to discover services; ATT request waits remain eight seconds. Native timeout replies preserve `route_timeout`, which is retryable, instead of becoming a generic internal failure.
- Linux previously reused any already-connected device and waited for `ServicesResolved`. An incoming BLE link left from the opposite role need not have resolved remote services. Explicit control dialing now disconnects and opens an owned bearer for an **unpaired, untrusted endpoint advertising Croc Service Data**. It does not forcibly disconnect paired/trusted devices; scanning never calls this path. Hardware role-reversal repeats are the required validation of this change.
- A socket reset/broken pipe during TLS handshake is now classified as interrupted transport rather than invalid identity. Regression tests cover `ECONNRESET` and `EPIPE`. Authentication failures have local diagnostic context (validity period, changed pin, malformed hello, changed discovery token); raw tokens and keys are not logged by these messages. The UI retains its generic verification failure.
- Wi-Fi Direct setup version is now **6** for connect acceptance and payload-drained barriers. Different setup versions disable the upgrade rather than attempting different message sequences. Both installed apps must be updated together.
- Core Nearby and engine race tests passed after the transport classification and version changes. The independent Linux BlueZ race tests passed after the owned-bearer change. Three full role-reversal rounds and final release installation are still being checked; do not infer their outcome from the isolated reverse pass.

### Owned incoming bearer cleanup

The decisive trace showed two **different** Android BLE addresses: an old incoming link remained connected with Croc's GATT UUID, while the next outgoing dial targeted a new advertising address and timed out. Resetting only the new endpoint does not retire that old link. The Linux GATT server now tracks devices that actually opened its Croc control characteristic. It retires their unpaired/untrusted physical bearer after queued close frames drain (or at server shutdown), instead of only closing the local pipe. A generation check prevents delayed cleanup from disconnecting a replacement session. The regression test covers that replacement case; existing frame-drain tests remain passing.

The hardware harness also needed two corrections. BLE runs no longer start UDP discovery on Linux: a saved Android AP can reconnect between groups, and the old standalone send API would otherwise choose its advertised LAN address. The Android fixture now rejects a UDP candidate in this run. Additionally, a payload-completed event can precede deferred OS cleanup; the fixture waits for local `transfer_active=false` and a remote idle acknowledgement **before** opening the reverse GATT session. These are coordination-only checks through the USB test API; file bytes still must travel over the asserted Wi-Fi Direct route and match SHA-256.

The earlier partial run completed five transfers, but its last reverse attempt used a LAN candidate and failed; it is not counted as a clean BLE repeat. A second run confirmed that starting the reverse client during the previous link's disconnect can interrupt it. Final repetition with BLE-only discovery and an idle barrier is recorded in `resume-ready-rounds-{host,device}.log`.

### Completion drain before group teardown

A full run reached all six correct Linux receive/send hashes, yet Android's last sender still got `ECONNABORTED` while reading its completion result. The receiver had queued `transfer_complete` and immediately removed the P2P interface. `Session.Close` also ran network cleanup before closing TLS/TCP. The fix closes the data socket first and, for standalone Wi-Fi Direct file transfers, exchanges `wifi_direct_payload_done` over the original authenticated BLE control stream before either side closes the group. The sender only confirms after it has read the final result; this keeps interface teardown from deleting that in-flight result. Connection-first CrocDrop sessions retain their persistent P2P lease between files.

Setup protocol version **6** identifies this extra stage. New race tests ensure the receiver cannot finish before the sender confirms, and that the TCP socket closes before network cleanup. `ECONNABORTED` is a retryable interrupted route rather than an internal or identity failure. Core Nearby and engine race suites pass (`resume-drain-core-tests.log`). Final hardware repeat: `resume-drain-rounds-{host,device}.log`.

Linux setup now retries a timeout once, before writing the Croc open opcode or TLS data, after closing the owned/pending bearer. It does not retry permanent errors or a cancelled context, and never retries a certificate/pin failure. Regression tests cover timeout recovery, permanent failure and cancellation (`resume-bluez-tests.log`).

### BlueZ connection abort and autonomous Android group

The next clean run stopped before TLS with BlueZ `le-connection-abort-by-local`. [Bleak's BlueZ client](https://github.com/hbldh/bleak/blob/develop/bleak/backends/bluezdbus/client.py) treats this as a transient connection attempt and waits for disconnection before retrying. Croc now recognizes that exact BlueZ failure, retires its owned bearer, and allows one setup-only retry. Exhaustion preserves an interrupted-route error instead of an internal error; cancellation and permanent failures remain non-retryable at this layer. The bounded-retry regression and BlueZ race suite pass.

Android now explicitly creates its autonomous GO group before the prepared barrier, then invites the Linux peer after activation. This uses the documented [createGroup/connect semantics](https://developer.android.com/reference/android/net/wifi/p2p/WifiP2pManager): connect from an existing group invites a peer. Linux requires a peer observed since the current discovery started, using NetworkManager's [WifiP2PPeer LastSeen](https://networkmanager.dev/docs/api/1.48.0/gdbus-org.freedesktop.NetworkManager.WifiP2PPeer.html), to avoid selecting a cached old group. These changes are experimental until repeat hardware results below establish their behavior.

Current repeat evidence: `resume-abort-retry-{host,device}.log`. No clean three-round success has been established yet. Prior runs with correct Linux hashes but an Android completion failure are not counted as successful bidirectional runs.

The early autonomous-group experiment failed: this OPPO created a GO on 5765 MHz, with zero clients, and removed it after 9,926 ms (`resume-autonomous-p2p-state.txt`). Group creation was moved to activation, after bilateral peer discovery, so the idle timeout is not spent transporting preparation over BLE. This is still pending hardware validation, not an established fix.

A separate Linux setup change holds a private BlueZ discovery lease through GATT service resolution. The ordinary UI scanner pauses when the engine becomes busy; the setup lease prevents the last local discovery owner disappearing while connecting an unpaired endpoint. It is released before TLS/P2P. Missing/expired BlueZ endpoints now produce retryable `peer_expired` rather than a generic internal error. BlueZ race tests pass (`resume-bluez-lease-tests.log`). The next hardware record is `resume-lease-{host,device}.log`.

### Channel compatibility — setup version 7

A privileged read of NetworkManager/wpa_supplicant logs captured the explicit failure `P2P: No common channels found` at 09:34:40. The autonomous Android group selected 5 GHz while this Linux station remained on channel 11 / 2462 MHz. This is direct evidence of a channel negotiation failure; it is not evidence of a missing Location or Bluetooth permission.

Linux now includes its active station frequency with its P2P address in the **authenticated** peer hint (`{"a":"<MAC>","f":2462}`, or frequency zero without an active AP). Android creates the temporary, nonpersistent group on that requested frequency, with a random SSID and random WPA passphrase. Without a requested frequency it selects the 2.4 GHz band. Credentials are neither advertised nor logged. WPS invitation and pinned/exporter-bound TLS still identify the peer; a shared radio frequency alone is not authentication. [Android's group configuration API](https://developer.android.com/reference/android/net/wifi/p2p/WifiP2pConfig.Builder.html) documents operating-frequency selection and its failure behavior. This does not force every adapter to support every requested frequency.

Wi-Fi Direct setup version is now **7**; both apps require updating. Core Nearby race tests and bridge race tests pass (`resume-frequency-{core,bridge}-tests.log`). Hardware repeat remains pending.

After a failed initial BLE attempt, setup retry now reobserves the same discovery token from radio events instead of dialing an expired cached address again. The scanner remains alive until the replacement bearer is established. Discovery names are not used for this correlation, and the original TLS token/pin/SAS checks remain in force. No matching beacon within twelve seconds reports retryable `peer_expired`. The BlueZ race suite passes (`resume-bluez-rediscover-tests.log`). Current hardware logs: `resume-rediscover-{host,device}.log`.

### NetworkManager roles: correction to the autonomous-group experiment

The autonomous GO experiment is **removed** from the current Android implementation. It fixed the selected channel but did not establish the link: NetworkManager's [1.36.6 supplicant connector](https://github.com/NetworkManager/NetworkManager/blob/1.36.6/src/core/supplicant/nm-supplicant-interface.c) calls P2P Connect with `join=false`, `persistent=false`, and `go_intent=7`. Its [P2P device implementation](https://github.com/NetworkManager/NetworkManager/blob/1.36.6/src/core/devices/wifi/nm-device-wifi-p2p.c) also handles Group Owner mode and automatically uses shared IPv4 configuration when selected as GO. Earlier assumptions that this provider could only join were incorrect.

Croc now uses bilateral GO negotiation. Linux advertises host capability and implements peer-specific hosting using NetworkManager. Both Linux HostForPeer and Join start discovery and return before waiting for a peer; their Prepare stage waits for discovery. This prevents the host waiting for Android discovery before Android receives the host hint and starts Join. Android uses GO intent 15 as the logical host and 0 as the joiner; NetworkManager negotiates with intent 7. Linux-to-Linux no longer fails solely because both providers claimed they could not host. The authenticated Linux hint still includes frequency as diagnostic negotiation information; it is **not** currently enforced through autonomous group creation.

Regression coverage: a private D-Bus fixture proves Linux starts discovery before waiting for the peer, rejects completion before an observation, and releases its discovery session. Core tests cover receiver-host, sender-host and both-host configurations, including pinned identity and group cleanup. Race suites pass (`resume-linux-host-tests.log`, `resume-host-matrix-core-tests.log`). These fixtures test protocol/native adapter behavior, not a second physical Linux or Android radio.

Only one Linux machine and one Android phone are available; the owner confirmed no second device. Android↔Android and Linux↔Linux hardware verification remains unavailable. A single Bluetooth power cycle was performed on both available radios before `resume-clean-negotiation-{host,device}.log`; do not describe that run as never requiring an initial reset.


## Release findings — 2026-11-28

The decisive Android invitation issue was an **empty Linux OS P2P/WPS DeviceName**. Android reported a peer with an empty name; the supplicant WPS property was confirmed as `s ""`. The Android 13 [WifiDialogActivity source](https://android.googlesource.com/platform/packages/modules/Wifi/+/refs/tags/android-13.0.0_r1/WifiDialog/src/com/android/wifi/dialog/WifiDialogActivity.java) refuses to create the received-invitation dialog for an empty device name. Its process self-termination after finishing is documented in the same source; a SIGKILL exit alone must not be labelled an app crash.

The installed Croc P2P Name helper checks only NetworkManager P2P-backed supplicant interfaces and fills an empty name from the system hostname. It does not accept caller-supplied names, paths or shell commands, change radio power, restart networking, or alter an existing custom name. It is D-Bus activated, exits when idle, and runs with systemd restrictions. Three unit tests pass for empty-name setup, preserving custom/unrelated interfaces and bounded UTF-8. A host test deliberately cleared the test radio name: opening the final Linux release restored `ThinkBook-14-G6-IRL`, verified through the helper. This is installed on the owner's machine and included as `setup-wifi-direct.sh` in the Linux bundle.

Additional fixes since the early experimental logs:

- Linux implements Activate separately from Ready: issue NetworkManager connection immediately after both peers prepared, then await OS group/IP after activation acknowledgement. A private D-Bus test checks this timing, idempotence, IP and cleanup.
- Linux host preference is authenticated in setup version 8. Without it Android GO could move this single-radio Linux station to an incompatible channel. Host capability depends on a DHCP server; the UI explains missing dnsmasq without claiming the radio itself lacks P2P.
- Android BUSY during activation can mean an incoming system invitation. The app waits for that invitation instead of immediately cancelling it; it only claims a matching group and still pins the data TLS identity. Both connection and transfer UI explain system confirmation.
- Failed OS negotiation is distinguished from unsupported hardware, and its error survives an unsuccessful LAN fallback.
- The connection-first handover retains BLE until ConnectionEndpoint confirms the new pinned P2P channel. A regression test fails on the previous ordering and passes after the fix.

Release evidence before the latest continuation: native route `wifi_direct` and both connected composers were observed at 10:24:53 (`final-release-status.log`, `final-{linux,android}-screen.png`). The session still had the same connection ID at 10:34:53 (`final-ten-minute-status.log`), after a 16,777,249-byte Linux→Android transfer and returning to the composer. An Android progress screenshot shows the actual receive stream. The Linux send was initiated through the installed C ABI, so this is transport/receiver evidence, not a complete sender-button UI test. Earlier three-round standalone fixtures did not all pass; do not count them as clean reliability validation.

Latest checks before continuation: core Nearby and engine race suites, BlueZ race suite, bridge race suite, 24 Flutter tests, Flutter analyze, helper unit tests, Linux release and Android arm64 release builds passed. Android↔Android and Linux↔Linux remain software-tested only because there is no second phone or Linux radio.

### Continuation at 12:13–12:22

The final installed release reconnected from the Android BLE list after Linux was relaunched. The Android system invitation now displayed the expected Linux name and was accepted. Native connection route was `wifi_direct` (`continued-transfer-status.log`). A 16,777,249-byte file selected and sent using the Android UI arrived at `/home/tuan/Downloads/000-croc-verification.bin`; host SHA-256 exactly matched the staged source: `b931c41b32acbdf270f4e4d7b705726911ba9290f6cc4a9f48aa88c6e68269a2`. Both devices returned to their connected composer (`continued-receive-linux.png`, `continued-send-android.png`). USB was used for UI/debug commands and staging the source before sending; the app transfer used the verified P2P session.

A subsequent attempt to open the Linux file chooser was followed by a disconnected device session. The cause is not established; do not count the reconnect as full reliability acceptance. Android was later found with its display off. On resume Croc previously reapplied foreground/keep-awake only when a file transfer was busy, although an idle connected device session also requires that service. It now reapplies for either a busy transfer **or an existing connection**. Connection heartbeat termination now logs the route and transport reason to distinguish a radio failure from local/session cleanup. Engine race tests, 24 Flutter tests and analyze pass after this change. Updated release builds are recorded in `continued-{linux,android}-build.log`.


### Linux duplicate launch

During final reinstallation, closing the old window left its engine process running. A second launch used Flutter's template `G_APPLICATION_NON_UNIQUE`, allowing another radio owner. The stale process was stopped. The Linux runner now registers a unique GApplication and presents an existing window on repeated activation. Final verification must launch the installed app twice and check that one engine/window remains. This explains a concrete test-environment conflict; it does not establish that all earlier radio disconnects had this cause.

### Final installed smoke check (12:24–12:28)

After installing the foreground-resume fix and the unique Linux runner, launching Linux twice returned one process, one visible Croc window and one owned application D-Bus name. Android was restarted cleanly. Selecting **BLE → Wi-Fi Direct**, accepting the trusted Croc connection on Linux and accepting the named Android system invitation established a new verified `wifi_direct` session. The final installed Linux engine sent 16,777,249 bytes; Android showed receive progress and returned to its connected composer, and native status retained the P2P session (`latest-linux-send.log`, `latest-android-result.xml`, `latest-p2p-status.log`). The sender was triggered through its C ABI because desktop picker automation could not finish entering the path; this is not a sender-button UX acceptance test. The earlier Android→Linux transfer was initiated through the actual Android picker/send UI and independently hash-verified on Linux.

The latest installed artifacts and SHA-256 are in `new-app/test-results/final-artifacts.sha256`. Linux archive includes runtime media and the P2P name setup script/helper. Reliability acceptance remains partial: no clean three-round standalone role-reversal result, one unexplained chooser-era disconnect before the last fixes, and no Android↔Android or Linux↔Linux physical pair available. No broad compatibility guarantee is made.

## Open QuickShare station upgrade — 2026-11-29

Reference inspected: [Open QuickShare](https://github.com/ignotusbucius/open-quickshare), commit `5726d3fe51f98659d987e87d47a4a46a0d9e20d1`, particularly `core_lib/src/hdl/hotspot.rs::join_wifi` and `outbound.rs::join_and_upgrade`. Its Linux side joins the Android-owned group's WPA2 SSID as a normal Wi-Fi station, rather than discovering a P2P peer and negotiating WPS with NetworkManager. It also supports a Linux-hosted hotspot in its reverse-role path.

This update reimplements the Android-owner/station-join strategy using Android `createGroup` and NetworkManager D-Bus, without copying Rust source (upstream is GPL-3.0). Linux/Android prefer Android as owner. The existing Linux/Linux P2P backend and Android/Android negotiation remain. Setup version 9 carries bounded (512-byte) group credentials only over authenticated BLE control. Credentials are not placed in advertising, process arguments or application logs. Both installed apps must be upgraded together.

Linux uses a temporary, non-autoconnecting WPA2 station profile, binds its lifetime to its D-Bus client, obtains its address via DHCP, and restores its prior connection when the shared device session disconnects. A user's independently selected replacement network is preserved. The P2P/WPS name helper is no longer needed for station joining. Native code only supplies the network: engine negotiation, PAKE binding and Croc TCP data transport remain in `croc-engine`; stopping a stream does not close the device session/network.

Regression checks cover station activation without P2P discovery, WPA2 settings, IPv4 readiness, idempotent cleanup, prior-network restoration, and the existing nearby negotiation suite. Hardware results are recorded separately below.

Physical validation (Linux ThinkBook ↔ OPPO Android 13): repeated PAKE pairing through BLE, autonomous Android group, Linux station DHCP (`192.168.49.74`), confirmed shared TCP session. The final run sent the 60-byte Unicode text `Croc BLE station TCP check 2026-11-29 — tiếng Việt ✓` through Croc successfully; Android history also records completion at 60 B. The shared connection remained after sending. Disconnect restored the Linux `Tuan` network and removed the Android group. See [saved evidence](../new-app/test-results/open-quickshare-station/linux-oppo-live.log).

A first physical attempt associated successfully but lost its bootstrap before session completion; a retry and subsequent runs completed. Hardware verification therefore demonstrates the successful path and repeated reconnection, not exhaustive reliability across radios or Android vendors. Binary files in both directions (including empty and ~1 MiB payloads), shared-session heartbeat/cleanup, and stopping QUIC streaming passed automated engine regression checks; binary-file hardware transfer was not repeated in this update.

Testing exposed a separate handoff bug: synchronous BlueZ cleanup kept the engine's transfer handle occupied after `connection.connected`, so immediately selecting Send could fail as busy. Cleanup now runs asynchronously after the confirmed TCP handoff. The connection regression deliberately blocks bootstrap cleanup until after its transfers and confirms sending remains possible, while retaining the earlier guard against retiring BLE before the TCP endpoint exchange. Diagnostic setup failures now include their phase without logging group credentials.

## Android nonempty group credentials — 2026-11-29

Android setup v10 removes `requestDeviceInfo().deviceName` and name-based peer discovery from the connection path. A group owner supplies an explicit random ASCII SSID (`DIRECT-xy-Croc-…`, under 32 bytes) and a fresh 32-character cryptographic passphrase to the public API-29 `createGroup(config)` API. Both Android P2P clients and Linux stations receive these credentials over authenticated Croc BLE control. Android joins through `connect(config)` using the same SSID/passphrase; no hidden name-setting API or placeholder device name is used. Both peers must update to v10.

`WifiDirectCredentials` validates every remote offer before OS connection. Missing, empty or whitespace-only owner group-info fields use the values actually supplied to `createGroup(config)`; a changed SSID without its password is rejected. Thus an empty SSID is never emitted as a usable group offer. OS/network failures still fail the operation instead of advertising a fabricated network. Group cleanup can identify a live owned group by its recorded interface if the vendor temporarily omits its name; blank group names are not persisted as identifiers for restart cleanup. Temporary null/empty interface information is handled while waiting for IPv4.

Three Android unit tests exercise absent/blank vendor fields, generated credentials, malformed remote SSIDs/passphrases and unknown renamed groups. Engine regressions exercise Wi-Fi Direct negotiation and native Croc file transfers both ways. Hardware validation is listed below.

Hardware result: OPPO initiated PAKE over BLE, explicitly created `DIRECT-vb-Croc-gd68W9fg`, Linux joined it and obtained `192.168.49.74`; sending the 60-byte Unicode text through Croc completed. The device session remained active after the transfer; disconnect restored the prior Linux Wi-Fi and Android removed the group. [Evidence](../new-app/test-results/android-nonempty-ssid/linux-oppo-live.log). An initial Linux-initiated GATT attempt after APK replacement did not reach PAKE; after restarting the phone app the phone-initiated attempt succeeded. This BLE setup observation is separate from the validated SSID creation.

Credential tests: 3 passed, zero failures. Nearby and engine connection/file regressions passed with the race detector. Android-to-Android credential joining uses the public API-29 configuration path but has not been physically retested here: only OPPO was attached; Redmi was absent. Missing-name behavior is covered through injected null/blank credential observations, without changing the owner's system device name or app data.
