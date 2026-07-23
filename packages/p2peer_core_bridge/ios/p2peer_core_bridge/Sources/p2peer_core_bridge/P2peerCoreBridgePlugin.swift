import Flutter
import Mobilecore
import UIKit

public class P2peerCoreBridgePlugin: NSObject, FlutterPlugin {
  private let coreQueue = DispatchQueue(label: "com.p2peer.mobilecore", qos: .userInitiated)
  private var client: MobilecoreClient?

  public static func register(with registrar: FlutterPluginRegistrar) {
    let channel = FlutterMethodChannel(name: "p2peer_core_bridge", binaryMessenger: registrar.messenger())
    let instance = P2peerCoreBridgePlugin()
    registrar.addMethodCallDelegate(instance, channel: channel)
  }

  public func handle(_ call: FlutterMethodCall, result: @escaping FlutterResult) {
    coreQueue.async { [weak self] in
      guard let self else { return }
      self.handleOnCoreQueue(call, result: result)
    }
  }

  private func handleOnCoreQueue(_ call: FlutterMethodCall, result: @escaping FlutterResult) {
    let arguments = call.arguments as? [String: Any]
    var coreError: NSError?

    switch call.method {
    case "create":
      let config = arguments?["config"] as? String ?? ""
      guard let coreClient = MobilecoreNewClient(config, &coreError) else {
        finish(result, error: coreError, fallback: "Unable to create P2P Core")
        return
      }
      client = coreClient
      finish(result, value: Int(coreClient.apiVersion()))
    case "login":
      guard let client else {
        finish(result, code: "core_not_ready", message: "P2P Core has not been created")
        return
      }
      let username = arguments?["username"] as? String ?? ""
      let password = arguments?["password"] as? String ?? ""
      let payload = client.login(username, password: password, error: &coreError)
      finish(result, value: payload, error: coreError)
    case "nodes":
      guard let client else {
        finish(result, code: "core_not_ready", message: "P2P Core has not been created")
        return
      }
      let payload = client.nodes(&coreError)
      finish(result, value: payload, error: coreError)
    case "connect":
      guard let client else {
        finish(result, code: "core_not_ready", message: "P2P Core has not been created")
        return
      }
      let nodeID = arguments?["node_id"] as? String ?? ""
      let payload = client.connect(nodeID, error: &coreError)
      finish(result, value: payload, error: coreError)
    default:
      DispatchQueue.main.async { result(FlutterMethodNotImplemented) }
    }
  }

  private func finish(_ result: @escaping FlutterResult, value: Any? = nil, error: NSError? = nil, fallback: String = "P2P Core request failed") {
    if let error {
      finish(result, code: "core_error", message: error.localizedDescription)
      return
    }
    DispatchQueue.main.async { result(value) }
  }

  private func finish(_ result: @escaping FlutterResult, code: String, message: String) {
    DispatchQueue.main.async { result(FlutterError(code: code, message: message, details: nil)) }
  }
}
