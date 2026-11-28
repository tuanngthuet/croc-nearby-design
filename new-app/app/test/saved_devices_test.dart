import 'package:croc_nearby_app/saved_devices.dart';
import 'package:croc_nearby_app/transfers.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';

class SavedTransfers extends Transfers {
  SavedTransfers(super.preferences);
  final commands = <Map<String, Object?>>[];
  @override
  Future<Map<String, dynamic>> savedAction(Map<String, Object?> request) async {
    commands.add(request);
    return {'ok': true};
  }
}

void main() {
  late SavedTransfers transfers;
  setUp(() async {
    SharedPreferences.setMockInitialValues({});
    transfers = SavedTransfers(await SharedPreferences.getInstance());
  });
  tearDown(() => transfers.dispose());
  Future<void> show(WidgetTester tester) => tester.pumpWidget(MaterialApp(
      home: Scaffold(body: SavedDevicesView(transfers: transfers))));

  testWidgets('missing FCM configuration is explicit', (tester) async {
    transfers.savedDevices = {'available': true, 'peers': []};
    await show(tester);
    expect(find.textContaining('Chưa cấu hình FCM.'), findsOneWidget);
    expect(find.text('Chưa có thiết bị đã lưu.'), findsOneWidget);
  });

  testWidgets('delete requires consent and sends only peer identity',
      (tester) async {
    transfers.savedDevices = {
      'available': true,
      'fcm_configured': true,
      'peers': [
        {
          'device_id': 'peer-a',
          'name': 'Điện thoại 😄',
          'confirmed': true,
          'linked': true,
          'auto_receive': false
        }
      ]
    };
    await show(tester);
    expect(find.text('Điện thoại 😄'), findsOneWidget);
    await tester.tap(find.byTooltip('Xóa thiết bị'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 350));
    expect(transfers.commands, isEmpty);
    await tester.tap(find.text('Hủy'));
    await tester.pumpAndSettle();
    expect(transfers.commands, isEmpty);
    await tester.tap(find.byTooltip('Xóa thiết bị'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 350));
    await tester.tap(find.text('Xóa'));
    await tester.pumpAndSettle();
    expect(transfers.commands, [
      {'operation': 'forget', 'peer_id': 'peer-a'}
    ]);
  });

  test('peer compatibility classification survives history persistence', () {
    for (final kind in [
      'croc_original',
      'app_paired',
      'pairing_incomplete',
      'saved_device'
    ]) {
      final record = TransferHistory(TransferDirection.receive, 'completed',
          123, DateTime.utc(2026, 11, 29),
          peerKind: kind);
      expect(TransferHistory.fromJson(record.toJson()).peerKind, kind);
    }
  });
}
