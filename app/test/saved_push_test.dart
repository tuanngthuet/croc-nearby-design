import 'package:croc_nearby_app/saved_push.dart';
import 'package:croc_saved_inbox/croc_saved_inbox.dart';
import 'package:firebase_messaging/firebase_messaging.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  test('Flutter background FCM hands control data to the service plugin',
      () async {
    final calls = <MethodCall>[];
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(CrocSavedInbox.channel, (call) async {
      calls.add(call);
      return null;
    });
    addTearDown(() => TestDefaultBinaryMessengerBinding
        .instance.defaultBinaryMessenger
        .setMockMethodCallHandler(CrocSavedInbox.channel, null));
    await savedPushBackground(
        const RemoteMessage(data: {'croc': 'authenticated-envelope'}));
    expect(calls.single.method, 'wake');
    expect(calls.single.arguments, {
      'data': {'croc': 'authenticated-envelope'}
    });
  });
}
