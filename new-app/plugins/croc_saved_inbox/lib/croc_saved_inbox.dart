import 'package:flutter/services.dart';

/// Registered in both the UI engine and FlutterFire's background engine.
class CrocSavedInbox {
  static const channel = MethodChannel('croc/saved-inbox');
  static Future<void> wake({String? token, Map<String, dynamic>? data}) =>
      channel.invokeMethod<void>('wake', {
        if (token != null) 'token': token,
        if (data != null) 'data': data,
      });
}
