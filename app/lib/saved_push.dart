import 'dart:async';
import 'dart:io';
import 'package:croc_saved_inbox/croc_saved_inbox.dart';
import 'package:firebase_core/firebase_core.dart';
import 'package:firebase_messaging/firebase_messaging.dart';
import 'package:flutter/foundation.dart';

@pragma('vm:entry-point')
Future<void> savedPushBackground(RemoteMessage message) async {
  // The plugin is registered in FlutterFire's background engine too. Do not
  // depend on an Activity's method channel or run a transfer in this isolate.
  await CrocSavedInbox.wake(data: message.data);
}

class SavedPush {
  static bool _ready = false;
  static final List<StreamSubscription<dynamic>> _subscriptions = [];
  static Future<void> initialize(Map<String, dynamic> config) async {
    if (!Platform.isAndroid || _ready) return;
    if ((config['api_key'] as String? ?? '').isEmpty ||
        (config['android_app_id'] as String? ?? '').isEmpty) {
      return;
    }
    await Firebase.initializeApp(
        options: FirebaseOptions(
            apiKey: config['api_key'] as String,
            appId: config['android_app_id'] as String,
            messagingSenderId: config['sender_id'] as String,
            projectId: config['project_id'] as String));
    FirebaseMessaging.onBackgroundMessage(savedPushBackground);
    Future<void> deliver(RemoteMessage m) => CrocSavedInbox.wake(data: m.data);
    void report(Object e) =>
        debugPrint('Croc push unavailable: ${e.runtimeType}');
    _subscriptions.add(FirebaseMessaging.onMessage
        .listen((m) => unawaited(deliver(m).catchError(report))));
    _subscriptions.add(FirebaseMessaging.onMessageOpenedApp
        .listen((m) => unawaited(deliver(m).catchError(report))));
    _subscriptions.add(FirebaseMessaging.instance.onTokenRefresh.listen(
        (t) => unawaited(CrocSavedInbox.wake(token: t).catchError(report))));
    _ready = true;
    final initial = await FirebaseMessaging.instance.getInitialMessage();
    if (initial != null) await deliver(initial);
  }

  static Future<String> token({bool requestPermission = false}) async {
    if (!Platform.isAndroid || !_ready) return '';
    if (requestPermission) await FirebaseMessaging.instance.requestPermission();
    final token = await FirebaseMessaging.instance.getToken() ?? '';
    if (token.isNotEmpty) await CrocSavedInbox.wake(token: token);
    return token;
  }
}
