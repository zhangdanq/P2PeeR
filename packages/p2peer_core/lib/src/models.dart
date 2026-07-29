enum ClientPhase {
  signedOut,
  authenticating,
  ready,
  connecting,
  connected,
  failed,
}

final class PeerNode {
  const PeerNode({
    required this.id,
    required this.name,
    required this.runtime,
    required this.status,
  });

  factory PeerNode.fromJson(Map<String, Object?> json) => PeerNode(
    id: json['id'] as String? ?? '',
    name: json['name'] as String? ?? '',
    runtime: json['runtime'] as String? ?? '',
    status: json['status'] as String? ?? '',
  );

  final String id;
  final String name;
  final String runtime;
  final String status;

  bool get isOnline => status == 'online';
}

final class PlaybackProfile {
  const PlaybackProfile({
    required this.requiresTranscode,
    required this.preferredDelivery,
    required this.estimatedBitrateKbps,
  });

  factory PlaybackProfile.fromJson(Map<String, Object?> json) =>
      PlaybackProfile(
        requiresTranscode: json['requires_transcode'] as bool? ?? false,
        preferredDelivery: json['preferred_delivery'] as String? ?? '',
        estimatedBitrateKbps: json['estimated_bitrate_kbps'] as int? ?? 0,
      );

  final bool requiresTranscode;
  final String preferredDelivery;
  final int estimatedBitrateKbps;
}

final class CatalogEntry {
  const CatalogEntry({
    required this.id,
    required this.name,
    required this.path,
    required this.kind,
    required this.sizeBytes,
    required this.container,
    required this.durationSeconds,
    required this.playable,
    required this.playback,
  });

  factory CatalogEntry.fromJson(Map<String, Object?> json) => CatalogEntry(
    id: json['media_id'] as String? ?? '',
    name: json['name'] as String? ?? '',
    path: json['path'] as String? ?? '',
    kind: json['kind'] as String? ?? '',
    sizeBytes: json['size_bytes'] as int? ?? 0,
    container: json['container'] as String? ?? '',
    durationSeconds: json['duration_sec'] as int? ?? 0,
    playable: json['playable'] as bool? ?? false,
    playback: PlaybackProfile.fromJson(
      (json['playback_profile'] as Map?)?.cast<String, Object?>() ?? const {},
    ),
  );

  final String id;
  final String name;
  final String path;
  final String kind;
  final int sizeBytes;
  final String container;
  final int durationSeconds;
  final bool playable;
  final PlaybackProfile playback;
}

final class PeerConnection {
  const PeerConnection({required this.node, required this.catalog});

  final PeerNode node;
  final List<CatalogEntry> catalog;
}

final class ClientSnapshot {
  const ClientSnapshot({
    required this.phase,
    this.account = '',
    this.nodes = const [],
    this.connection,
    this.error = '',
  });

  const ClientSnapshot.signedOut() : this(phase: ClientPhase.signedOut);

  final ClientPhase phase;
  final String account;
  final List<PeerNode> nodes;
  final PeerConnection? connection;
  final String error;

  ClientSnapshot copyWith({
    ClientPhase? phase,
    String? account,
    List<PeerNode>? nodes,
    PeerConnection? connection,
    bool clearConnection = false,
    String? error,
  }) => ClientSnapshot(
    phase: phase ?? this.phase,
    account: account ?? this.account,
    nodes: nodes ?? this.nodes,
    connection: clearConnection ? null : connection ?? this.connection,
    error: error ?? this.error,
  );
}

enum TransferDirection { upload, download }

final class TransferProgress {
  const TransferProgress({
    required this.id,
    required this.name,
    required this.direction,
    required this.bytesDone,
    required this.bytesTotal,
    required this.bytesPerSecond,
    required this.state,
    this.savedPath,
  });

  final String id;
  final String name;
  final TransferDirection direction;
  final int bytesDone;
  final int bytesTotal;
  final int bytesPerSecond;
  final String state;
  final String? savedPath;
}
