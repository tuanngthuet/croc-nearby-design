import 'package:croc_nearby_app/core/models/transfer_models.dart';
import 'package:croc_nearby_app/core/utils/formatters.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  test('formatBytes and localized error hints work as expected', () {
    expect(formatBytes(0), '0 B');
    expect(formatBytes(1024), '1.0 KB');

    const err = CoreError(
      code: 'relay_unavailable',
      message: 'dial tcp failed',
      retryable: true,
    );
    expect(err.localizedHint, contains('relay'));
  });
}
