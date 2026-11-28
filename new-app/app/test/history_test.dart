import 'dart:convert';

import 'package:croc_nearby_app/transfers.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  test('history from an older app remains readable without a destination', () {
    final saved = <String, dynamic>{
      'direction': 'receive',
      'state': 'completed',
      'bytes': 4294967313,
      'at': '2026-11-21T10:30:00.000Z',
    };
    final record = TransferHistory.fromJson(saved);
    expect(record.destination, isNull);
    expect(record.bytes, 4294967313);
    expect(record.toJson(), saved);
  });

  test('a received directory survives history JSON persistence', () {
    final record = TransferHistory(
      TransferDirection.receive,
      'completed',
      512,
      DateTime.utc(2026, 11, 21),
      destination: '/home/user/Tải về/tệp nhận',
    );
    final restored = TransferHistory.fromJson(
      jsonDecode(jsonEncode(record.toJson())) as Map<String, dynamic>,
    );
    expect(restored.destination, record.destination);
    expect(restored.direction, TransferDirection.receive);
    expect(restored.state, 'completed');
    expect(restored.bytes, 512);
  });
}
