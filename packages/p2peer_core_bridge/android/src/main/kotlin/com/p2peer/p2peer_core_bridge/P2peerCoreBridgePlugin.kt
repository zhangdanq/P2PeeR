package com.p2peer.p2peer_core_bridge

import android.os.Handler
import android.os.Looper
import com.p2peer.core.mobilecore.Client
import com.p2peer.core.mobilecore.Mobilecore
import io.flutter.embedding.engine.plugins.FlutterPlugin
import io.flutter.plugin.common.MethodCall
import io.flutter.plugin.common.MethodChannel
import io.flutter.plugin.common.MethodChannel.MethodCallHandler
import io.flutter.plugin.common.MethodChannel.Result
import java.util.concurrent.Executors

/** P2peerCoreBridgePlugin */
class P2peerCoreBridgePlugin :
    FlutterPlugin,
    MethodCallHandler {
    // The MethodChannel that will the communication between Flutter and native Android
    //
    // This local reference serves to register the plugin with the Flutter Engine and unregister it
    // when the Flutter Engine is detached from the Activity
    private lateinit var channel: MethodChannel
    private val coreExecutor = Executors.newSingleThreadExecutor()
    private val mainHandler = Handler(Looper.getMainLooper())
    private var client: Client? = null

    override fun onAttachedToEngine(flutterPluginBinding: FlutterPlugin.FlutterPluginBinding) {
        channel = MethodChannel(flutterPluginBinding.binaryMessenger, "p2peer_core_bridge")
        channel.setMethodCallHandler(this)
    }

    override fun onMethodCall(
        call: MethodCall,
        result: Result
    ) {
        coreExecutor.execute {
            try {
                when (call.method) {
                    "create" -> {
                        val config = call.argument<String>("config").orEmpty()
                        val coreClient = Mobilecore.newClient(config)
                        client = coreClient
                        succeed(result, coreClient.apiVersion())
                    }
                    "login" -> {
                        val coreClient = requireClient()
                        succeed(
                            result,
                            coreClient.login(
                                call.argument<String>("username").orEmpty(),
                                call.argument<String>("password").orEmpty(),
                            ),
                        )
                    }
                    "nodes" -> succeed(result, requireClient().nodes())
                    "connect" -> succeed(
                        result,
                        requireClient().connect(call.argument<String>("node_id").orEmpty()),
                    )
                    else -> mainHandler.post { result.notImplemented() }
                }
            } catch (error: Exception) {
                mainHandler.post {
                    result.error("core_error", error.message ?: "P2P Core request failed", null)
                }
            }
        }
    }

    private fun requireClient(): Client =
        client ?: throw IllegalStateException("P2P Core has not been created")

    private fun succeed(result: Result, value: Any?) {
        mainHandler.post { result.success(value) }
    }

    override fun onDetachedFromEngine(binding: FlutterPlugin.FlutterPluginBinding) {
        channel.setMethodCallHandler(null)
        coreExecutor.shutdown()
    }
}
