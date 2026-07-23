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

iOS requires full Xcode. Android requires an Android SDK and NDK supported by
Go Mobile. Generated XCFramework/AAR files are build artifacts and are not
committed.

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
