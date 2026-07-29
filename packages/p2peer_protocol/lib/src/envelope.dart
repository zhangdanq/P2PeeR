import 'dart:convert';

const protocolVersion = 1;

final class ProtocolException implements Exception {
  const ProtocolException(this.message);

  final String message;

  @override
  String toString() => 'ProtocolException: $message';
}

final class ErrorBody {
  const ErrorBody({required this.code, required this.message});

  factory ErrorBody.fromJson(Map<String, Object?> json) => ErrorBody(
    code: json['code'] as String? ?? '',
    message: json['message'] as String? ?? '',
  );

  final String code;
  final String message;

  Map<String, Object?> toJson() => {'code': code, 'message': message};
}

final class Envelope {
  const Envelope({
    required this.type,
    this.requestId = '',
    this.payload,
    this.error,
  });

  factory Envelope.decode(String raw) {
    final decoded = jsonDecode(raw);
    if (decoded is! Map<String, Object?>) {
      throw const ProtocolException('envelope must be a JSON object');
    }
    return Envelope.fromJson(decoded);
  }

  factory Envelope.fromJson(Map<String, Object?> json) {
    final type = (json['type'] as String? ?? '').trim();
    if (type.isEmpty) {
      throw const ProtocolException('protocol message type is required');
    }
    final error = json['error'];
    return Envelope(
      type: type,
      requestId: json['request_id'] as String? ?? '',
      payload: json['payload'],
      error: error is Map<String, Object?> ? ErrorBody.fromJson(error) : null,
    );
  }

  final String type;
  final String requestId;
  final Object? payload;
  final ErrorBody? error;

  String encode() {
    if (type.trim().isEmpty) {
      throw const ProtocolException('protocol message type is required');
    }
    return jsonEncode(toJson());
  }

  Map<String, Object?> toJson() => {
    'type': type,
    if (requestId.isNotEmpty) 'request_id': requestId,
    if (payload != null) 'payload': payload,
    if (error != null) 'error': error!.toJson(),
  };

  Map<String, Object?> payloadAsMap() {
    if (payload case final Map<String, Object?> value) {
      return value;
    }
    throw const ProtocolException('envelope payload is not an object');
  }
}
