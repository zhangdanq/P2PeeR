# P2PeeR Universal Client

`apps/client` is the Flutter client shared by Android, iOS, macOS, Windows, and
Linux. Platform directories contain only native shells, permissions, signing,
and build metadata. Product behavior belongs in Dart packages and must not be
forked by platform.

## Runtime configuration

The control-plane URL is injected at compile or run time:

```bash
flutter run \
  --dart-define=P2PEER_CONTROL_PLANE=http://49.232.132.184:18080
```

The current default is the same HTTP test endpoint. HTTP is temporary and is
not a production security boundary. The client derives `ws://.../v1/signal`
from an `http://` URL and `wss://.../v1/signal` from an `https://` URL.

The current client peer ID is `desktop-app`. Control-plane routing already
depends on that identity, so it must not be renamed per platform until peer
capabilities and routing are migrated together.

## Layered architecture

```text
apps/client
  main.dart                 composition root and runtime configuration
  lib/presentation          adaptive Flutter UI and terminal rendering
       |                    depends only on core ports and models
       v
packages/p2peer_core        use cases, state, models, and abstract ports
                            has no Flutter or transport dependency

packages/p2peer_infrastructure
  HTTP, WebSocket, WebRTC, file, and SSH adapters
  depends on core + protocol + native Flutter plugins

packages/p2peer_protocol    platform-neutral envelopes and binary frames
                            has no dependency on UI or core
```

The actual package dependency edges are:

- `p2peer_client -> p2peer_core`
- `p2peer_client -> p2peer_infrastructure`
- `p2peer_infrastructure -> p2peer_core + p2peer_protocol`
- `p2peer_core` has no P2PeeR package dependency
- `p2peer_protocol` has no P2PeeR package dependency

Layer responsibilities:

| Layer | Owns | Must not own |
| --- | --- | --- |
| Platform shell | Permissions, entitlements, signing, native plugin registration, window/package metadata | Authentication, signaling, protocol branching, product state |
| Presentation | Widgets, adaptive navigation, user input, core ports and terminal/file state | Adapter construction, wire encoding, platform-specific permission logic |
| Composition root | Runtime configuration and concrete adapter construction | Screen state and wire encoding |
| Core | Use-case orchestration, snapshots, domain models, abstract ports | Flutter widgets, HTTP/WebRTC implementations |
| Infrastructure | HTTP and signaling gateways, WebRTC channels, SSH-over-DataChannel adapter | Screen state and visual decisions |
| Protocol | Message names, envelopes, binary frame validation and limits | UI, OS APIs, transport lifecycle |

`main.dart` is the only client file that constructs concrete infrastructure.
`p2peer_app.dart` receives `FileTransferPort` and `TerminalPortFactory`, so UI
tests and future native shells can replace transport implementations without
changing screens.

## Network paths

```text
credentials -> HTTP POST /v1/auth/login -> access token
token       -> HTTP GET  /v1/nodes      -> node list
token       -> WS(S)     /v1/signal     -> offer, answer, ICE candidates
WebRTC      -> control DataChannel      -> session handshake
WebRTC      -> catalog DataChannel      -> remote file catalog
WebRTC      -> transfer DataChannel     -> file bytes
WebRTC      -> ssh DataChannel          -> SSH packets and terminal stream
```

WebRTC DataChannels are encrypted by DTLS. The SSH channel additionally carries
the SSH protocol end to end. The universal client does not open a local TCP
listener; its SSH client runs in Dart over the DataChannel. This differs from
the Wails desktop client's loopback OpenSSH proxy.

## Platform configuration

| Platform | Current network policy | Native build baseline |
| --- | --- | --- |
| Android | `INTERNET` and network-state permissions; temporary cleartext base policy for the HTTP IP | API 36 compile/target, API 24 minimum, NDK `28.2.13676358`, JDK 17, Gradle 9.1, AGP 9.0.1 |
| iOS | Temporary ATS arbitrary-load exception; local-network purpose string for direct ICE paths | iOS 13+, full Xcode, Apple signing for devices |
| macOS | Sandbox outbound client entitlement; temporary ATS exception; debug server entitlement only for Flutter tooling | macOS 10.15+, full Xcode |
| Windows | Unpackaged Win32 apps allow outbound HTTP/WS by default; runs as the current user | Windows 10/11, Visual Studio 2022 Desktop C++, CMake 3.15+ |
| Linux | Host firewall controls outbound HTTP/WS; no application manifest permission exists | 64-bit Linux, CMake 3.13+, Ninja, `pkg-config`, GTK 3 development files, C++17 toolchain |

Only DataChannels are used, so camera and microphone permissions are
intentionally absent. Add them only when media capture is implemented and the
UI has a just-in-time permission flow.

### Android signing

Local release-mode builds fall back to the debug key. A distributable build
must create ignored file `android/key.properties`:

```properties
storeFile=/absolute/path/to/p2peer-upload.jks
storePassword=...
keyAlias=upload
keyPassword=...
```

The keystore and `key.properties` must stay outside version control. CI should
fail a publish job when these values are absent and should verify the resulting
APK/AAB signer before upload.

## Build prerequisites and commands

All platforms require the repository's Flutter stable SDK and Dart version
compatible with `sdk: ^3.12.2`, followed by:

```bash
cd apps/client
flutter pub get
flutter analyze
flutter test
```

Platform builds must run on a matching host:

```bash
# Android, from macOS/Linux/Windows with Android SDK and JDK 17
flutter build apk --debug \
  --dart-define=P2PEER_CONTROL_PLANE=http://49.232.132.184:18080

# iOS simulator, from macOS with full Xcode
flutter build ios --simulator --no-codesign \
  --dart-define=P2PEER_CONTROL_PLANE=http://49.232.132.184:18080

# macOS, from macOS with full Xcode
flutter build macos \
  --dart-define=P2PEER_CONTROL_PLANE=http://49.232.132.184:18080

# Windows, from Windows with Visual Studio Desktop C++ workload
flutter build windows \
  --dart-define=P2PEER_CONTROL_PLANE=http://49.232.132.184:18080

# Linux, from Linux with the GTK/C++ prerequisites above
flutter build linux \
  --dart-define=P2PEER_CONTROL_PLANE=http://49.232.132.184:18080
```

`flutter_webrtc` brings native WebRTC binaries on every platform. `flutter pub
get` succeeding is not enough: each target must compile and package its native
plugin on that target OS before a release is considered buildable.

## HTTP test exception and HTTPS migration

The current HTTP environment exposes credentials, bearer tokens, node metadata,
and WebSocket signaling to interception or modification. DTLS and SSH protect
their own data planes, but they do not make HTTP login or `ws://` signaling
safe. Do not treat the current mobile ATS/cleartext exceptions as production
configuration.

Migration order:

1. Assign the control plane a DNS name and a publicly trusted certificate whose
   SAN matches that name. Avoid a raw-IP certificate dependency.
2. Configure the TLS reverse proxy to preserve authorization headers and
   WebSocket upgrade semantics for `/v1/signal`; acceptance requires HTTP 101,
   not only a healthy `/healthz` response.
3. Build every client with
   `P2PEER_CONTROL_PLANE=https://<control-plane-host>` and verify login, node
   discovery, `wss://` signaling, ICE, all DataChannels, file transfer, and SSH.
4. Remove Android `android:usesCleartextTraffic`, the cleartext network security
   config, and both Apple `NSAllowsArbitraryLoads` entries.
5. Add a release gate that rejects non-HTTPS control-plane URLs. Keep local HTTP
   support in an explicit development flavor only if it remains necessary.
6. Rotate test credentials and tokens that were used over HTTP, then repeat the
   real end-to-end acceptance path on each supported platform.

Certificate trust, hostname/SNI correctness, proxy idle timeouts, WebSocket 101
upgrades, and device clock skew are independent migration risks. Validate them
before removing the temporary exceptions, then verify the exceptions are truly
absent from packaged release artifacts.

## Change rules

- Keep platform directories declarative and free of product behavior.
- Add shared use cases and ports to `p2peer_core`, wire formats to
  `p2peer_protocol`, and transport/OS adapters to `p2peer_infrastructure`.
- Do not import platform runner APIs into core or protocol packages.
- Do not edit generated plugin registrants or ephemeral Flutter files by hand.
- Validate dependency updates on all five native targets because
  `flutter_webrtc` is not a Dart-only dependency.
