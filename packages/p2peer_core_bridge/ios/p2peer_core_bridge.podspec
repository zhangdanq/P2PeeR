#
# To learn more about a Podspec see http://guides.cocoapods.org/syntax/podspec.html.
# Run `pod lib lint p2peer_core_bridge.podspec` to validate before publishing.
#
Pod::Spec.new do |s|
  s.name             = 'p2peer_core_bridge'
  s.version          = '0.0.1'
  s.summary          = 'Stable Flutter bridge for the P2PeeR Go Core SDK.'
  s.description      = <<-DESC
Bridges Flutter to the versioned P2PeeR Core XCFramework on iOS.
                       DESC
  s.homepage         = 'https://github.com/zhangdanq/P2PeeR'
  s.license          = { :file => '../LICENSE' }
  s.author           = { 'P2PeeR' => '2234910774@qq.com' }
  s.source           = { :path => '.' }
  s.source_files = 'p2peer_core_bridge/Sources/p2peer_core_bridge/**/*'
  s.vendored_frameworks = 'p2peer_core_bridge/Frameworks/Mobilecore.xcframework'
  s.dependency 'Flutter'
  s.platform = :ios, '15.0'

  # Flutter.framework does not contain a i386 slice.
  s.pod_target_xcconfig = { 'DEFINES_MODULE' => 'YES', 'EXCLUDED_ARCHS[sdk=iphonesimulator*]' => 'i386' }
  s.swift_version = '5.0'

  # If your plugin requires a privacy manifest, for example if it uses any
  # required reason APIs, update the PrivacyInfo.xcprivacy file to describe your
  # plugin's privacy impact, and then uncomment this line. For more information,
  # see https://developer.apple.com/documentation/bundleresources/privacy_manifest_files
  # s.resource_bundles = {'p2peer_core_bridge_privacy' => ['p2peer_core_bridge/Sources/p2peer_core_bridge/PrivacyInfo.xcprivacy']}
end
