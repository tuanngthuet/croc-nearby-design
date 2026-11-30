import 'package:croc_nearby_app/main.dart';
import 'package:croc_nearby_app/transfers.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';

class ConsentTransfers extends Transfers {
  ConsentTransfers(super.preferences);
  String? enteredCode;
  bool cancelled = false;
  @override
  void cancel() {
    cancelled = true;
    job!.consent = null;
    notifyListeners();
  }

  @override
  bool respondPairingCode(String code) {
    enteredCode = code;
    return true;
  }

  @override
  void open() {}
  @override
  bool get ready => true;
  @override
  Future<void> setNearby(bool enabled) async {
    nearbyActive = enabled;
  }
}

void main() {
  for (final width in [320.0, 360.0]) {
    testWidgets('SAS and media consent fit mobile width $width',
        (tester) async {
      tester.view.physicalSize = Size(width, 850);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.resetPhysicalSize);
      addTearDown(tester.view.resetDevicePixelRatio);
      SharedPreferences.setMockInitialValues({});
      final transfers = ConsentTransfers(await SharedPreferences.getInstance());
      addTearDown(transfers.dispose);
      transfers.job =
          TransferJob(TransferDirection.receive, {}, 'consent', 'attempt')
            ..consent = {
              'request_id': 'request',
              'kind': 'verify',
              'sas': '123456',
              'can_trust': true,
            };
      await tester.pumpWidget(MaterialApp(home: Home(transfers: transfers)));
      await tester.pumpAndSettle();
      expect(find.textContaining('123456'), findsOneWidget);
      expect(tester.takeException(), isNull);
      transfers.job!.consent = {
        'request_id': 'media',
        'kind': 'accept',
        'media': true,
        'name': 'Linux'
      };
      transfers.notifyListeners();
      await tester.pumpAndSettle();
      expect(find.textContaining('Xem màn hình của Linux'), findsOneWidget);
      expect(tester.takeException(), isNull);
    });
  }
  testWidgets('PAKE code input survives discovery updates', (tester) async {
    tester.view.physicalSize = const Size(320, 850);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.resetPhysicalSize);
    addTearDown(tester.view.resetDevicePixelRatio);
    SharedPreferences.setMockInitialValues({});
    final transfers = ConsentTransfers(await SharedPreferences.getInstance());
    addTearDown(transfers.dispose);
    transfers.job =
        TransferJob(TransferDirection.receive, {}, 'pairing', 'attempt')
          ..consent = {
            'request_id': 'input',
            'kind': 'pairing_input',
            'name': 'Linux'
          };
    await tester.pumpWidget(MaterialApp(home: Home(transfers: transfers)));
    await tester.pumpAndSettle();
    final input = find.widgetWithText(TextField, 'Mã ba từ');
    expect(input, findsOneWidget);
    expect(find.byType(AlertDialog), findsOneWidget);
    expect(find.widgetWithText(FilledButton, 'Xác nhận'), findsOneWidget);
    tester.view.viewInsets = const FakeViewPadding(bottom: 300);
    addTearDown(tester.view.resetViewInsets);
    await tester.pumpAndSettle();
    await tester.enterText(input, 'alpha-bravo-charlie');
    transfers.notifyListeners();
    await tester.pump();
    expect(find.text('alpha-bravo-charlie'), findsOneWidget);
    await tester.testTextInput.receiveAction(TextInputAction.done);
    await tester.pump();
    expect(transfers.enteredCode, 'alpha-bravo-charlie');
    expect(tester.takeException(), isNull);
    transfers.job!.consent = {
      'request_id': 'display',
      'kind': 'pairing_display',
      'name': 'Android',
      'code_phrase': 'alpha-bravo-charlie'
    };
    transfers.notifyListeners();
    await tester.pumpAndSettle();
    expect(find.byType(SelectableText), findsWidgets);
    expect(find.textContaining('Nhập mã này trên Android'), findsOneWidget);
    expect(find.byType(AlertDialog), findsOneWidget);
    expect(find.widgetWithText(FilledButton, 'Xác nhận'), findsNothing);
    expect(find.text('Tiếp tục'), findsNothing);
    expect(find.text('Đang chờ thiết bị kia nhập mã…'), findsOneWidget);
    await tester.tapAt(const Offset(2, 2));
    await tester.pump();
    expect(find.byType(AlertDialog), findsOneWidget);
    await tester.tap(find.widgetWithText(TextButton, 'Hủy'));
    await tester.pumpAndSettle();
    expect(transfers.cancelled, isTrue);
    expect(find.byType(AlertDialog), findsNothing);
    expect(tester.takeException(), isNull);
  });
  testWidgets('code display is centered and closes when connection completes',
      (tester) async {
    tester.view.physicalSize = const Size(1100, 800);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.resetPhysicalSize);
    addTearDown(tester.view.resetDevicePixelRatio);
    SharedPreferences.setMockInitialValues({});
    final transfers = ConsentTransfers(await SharedPreferences.getInstance());
    addTearDown(transfers.dispose);
    transfers.job = TransferJob(
        TransferDirection.send, {'connection': true}, 'pairing', 'attempt')
      ..consent = {
        'request_id': 'display',
        'kind': 'pairing_display',
        'name': 'Android',
        'code_phrase': 'alpha-bravo-charlie'
      };
    await tester.pumpWidget(MaterialApp(home: Home(transfers: transfers)));
    await tester.pump(const Duration(milliseconds: 250));
    final surface = find.descendant(
        of: find.byType(AlertDialog), matching: find.byType(Material));
    expect(tester.getCenter(surface.first).dx, closeTo(550, 1));
    expect(tester.getCenter(surface.first).dy, closeTo(400, 1));
    expect(find.byType(TextField), findsNothing);
    transfers.job = null;
    transfers.notifyListeners();
    await tester.pump(const Duration(milliseconds: 250));
    expect(find.byType(AlertDialog), findsNothing);
    expect(tester.takeException(), isNull);
  });
}
