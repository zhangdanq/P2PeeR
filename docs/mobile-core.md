# P2PeeR Mobile Core

The mobile application depends on the versioned `core/mobilecore` facade only.
WebRTC, signaling, ICE/TURN, reconnect, and protocol changes remain inside Core.
As long as `APIVersion = 1` remains compatible, iOS and Android application code
does not change when Core internals are updated.

## Build the native SDK

```bash
./scripts/build-mobile-core.sh ios
./scripts/build-mobile-core.sh android
```

iOS requires full Xcode and targets iOS 15 or newer. Android requires an Android
SDK and NDK supported by Go Mobile. Generated XCFramework/AAR files are build
artifacts and are not committed.

If Xcode is installed somewhere other than `/Applications/Xcode.app`, select it
for the build without changing the system-wide developer directory:

```bash
DEVELOPER_DIR=/Applications/Xcode-beta.app/Contents/Developer \
  ./scripts/build-mobile-core.sh ios
```

## Run the iOS application

```bash
cd apps/mobile
flutter pub get
flutter run -d ios \
  --dart-define=P2PEER_TURN_USERNAME=YOUR_USER \
  --dart-define=P2PEER_TURN_CREDENTIAL=YOUR_PASSWORD
```

The control-plane URL defaults to `http://49.232.132.184:18080` and can be
changed in the advanced settings on the login screen.

To verify a device build before configuring Apple code signing:

```bash
flutter build ios --no-codesign
```
