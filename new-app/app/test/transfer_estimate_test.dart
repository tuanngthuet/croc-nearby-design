import 'package:croc_nearby_app/transfers.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  TransferJob transferring() =>
      TransferJob(TransferDirection.send, const {}, 'transfer', 'attempt')
        ..state = 'transferring'
        ..bytesTotal = 10000
        ..bytesDone = 2000
        ..speed = 1000;

  test(
    'remaining duration uses remaining verified bytes and current speed',
    () {
      expect(transferring().estimatedRemaining, const Duration(seconds: 8));
      final resumed = transferring()..resumedBytes = 1500;
      expect(resumed.estimatedRemaining, const Duration(seconds: 8));
    },
  );

  test('resume alone and unstable speed do not produce an estimate', () {
    final resumedOnly = transferring()..resumedBytes = 2000;
    expect(resumedOnly.estimatedRemaining, isNull);
    for (final speed in [0.0, -1.0, double.nan, double.infinity]) {
      expect((transferring()..speed = speed).estimatedRemaining, isNull);
    }
    expect((transferring()..state = 'connecting').estimatedRemaining, isNull);
    expect((transferring()..bytesDone = 10000).estimatedRemaining, isNull);
    expect(
      (transferring()..finishedAt = DateTime.utc(2026)).estimatedRemaining,
      isNull,
    );
  });
}
