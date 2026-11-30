import 'dart:io';
import 'dart:convert';
import 'package:file_selector/file_selector.dart' as selector;
import 'package:flutter/services.dart';

const nativeChannel = MethodChannel('croc/native');

class AppPlatform {
  static Future<void> setVideoFullscreen(bool enabled) async {
    if (Platform.isAndroid) {
      await SystemChrome.setPreferredOrientations(enabled
          ? [DeviceOrientation.landscapeLeft, DeviceOrientation.landscapeRight]
          : []);
      await SystemChrome.setEnabledSystemUIMode(
          enabled ? SystemUiMode.immersiveSticky : SystemUiMode.edgeToEdge);
    } else if (Platform.isLinux || Platform.isWindows) {
      await nativeChannel.invokeMethod('windowFullscreen', enabled);
    }
  }

  static bool get isAndroid => Platform.isAndroid;
  static Map<String, dynamic>? paths;
  static String deviceName = boundedDeviceName(Platform.localHostname);

  static String boundedDeviceName(String value) {
    final name = value.trim();
    final out = StringBuffer();
    var bytes = 0;
    for (final rune in name.runes) {
      final character = String.fromCharCode(rune);
      final length = utf8.encode(character).length;
      if (bytes + length > 48) break;
      out.write(character);
      bytes += length;
    }
    return out.isEmpty
        ? (Platform.isAndroid
            ? 'Android'
            : Platform.isWindows
                ? 'Windows'
                : 'Linux')
        : out.toString();
  }

  // Host tools must use their own desktop settings rather than the private
  // GTK/GStreamer resources shipped inside a portable Croc bundle.
  static Map<String, String> get hostEnvironment {
    final env = Map<String, String>.from(Platform.environment);
    if (env['CROC_BUNDLED_RUNTIME'] != '1') return env;
    for (final key in env.keys.toList()) {
      if (key.startsWith('GST_') ||
          key.startsWith('GDK_PIXBUF_') ||
          const {
            'GIO_MODULE_DIR',
            'GTK_PATH',
            'GSETTINGS_SCHEMA_DIR',
            'FONTCONFIG_PATH',
            'FONTCONFIG_FILE',
            'SPA_PLUGIN_DIR',
            'PIPEWIRE_MODULE_DIR',
            'PIPEWIRE_CONFIG_DIR',
            'CROC_BUNDLED_RUNTIME'
          }.contains(key)) {
        env.remove(key);
      }
    }
    final original = env.remove('CROC_HOST_XDG_DATA_DIRS');
    if (original == null || original.isEmpty) {
      env.remove('XDG_DATA_DIRS');
    } else {
      env['XDG_DATA_DIRS'] = original;
    }
    return env;
  }

  static Future<void> initialize() async {
    if (Platform.isAndroid) {
      paths = Map<String, dynamic>.from(
          (await nativeChannel.invokeMapMethod<String, dynamic>('paths'))!);
      deviceName = boundedDeviceName(
          paths?['device_name'] as String? ?? Platform.localHostname);
    } else if (Platform.isLinux) {
      try {
        final result = await Process.run('hostnamectl', ['--pretty'],
                environment: hostEnvironment, includeParentEnvironment: false)
            .timeout(const Duration(seconds: 2));
        if (result.exitCode == 0 &&
            (result.stdout as String).trim().isNotEmpty) {
          deviceName = boundedDeviceName(result.stdout as String);
        }
      } on Object {
        // The system hostname remains available without systemd-hostnamed.
      }
    } else if (Platform.isWindows) {
      try {
        final nativePaths =
            await nativeChannel.invokeMapMethod<String, dynamic>('paths');
        if (nativePaths != null && nativePaths.isNotEmpty) {
          paths = Map<String, dynamic>.from(nativePaths);
        }
      } on Object {
        // Runner channel may be absent in unit/widget tests.
      }
      paths ??= _defaultWindowsPaths();
      deviceName = boundedDeviceName(
          paths?['device_name'] as String? ?? Platform.localHostname);
    }
  }

  static Map<String, dynamic> _defaultWindowsPaths() {
    final userProfile = Platform.environment['USERPROFILE'];
    final appData = Platform.environment['APPDATA'] ?? userProfile;
    final localAppData = Platform.environment['LOCALAPPDATA'] ?? appData;
    final home = (userProfile != null && userProfile.isNotEmpty)
        ? userProfile
        : Directory.current.path;
    final config = (appData != null && appData.isNotEmpty) ? appData : home;
    final cache = (localAppData != null && localAppData.isNotEmpty)
        ? '$localAppData\\croc-nearby\\cache'
        : '$home\\croc-nearby-cache';
    return {
      'home': home,
      'config': config,
      'cache': cache,
      'downloads': '$home\\Downloads',
      'device_name': Platform.localHostname,
    };
  }

  static String get defaultDestination {
    final configured = paths?['downloads'] as String?;
    if (configured != null && configured.isNotEmpty) return configured;
    if (Platform.isWindows) {
      final profile = Platform.environment['USERPROFILE'];
      if (profile != null && profile.isNotEmpty) {
        return '$profile\\Downloads';
      }
      return Directory.current.path;
    }
    return '${Platform.environment['HOME'] ?? Directory.current.path}/Downloads';
  }

  static Future<bool> canReceiveInto(String directory) async {
    if (Platform.isAndroid) {
      if (!directory.startsWith('content://')) return false;
      return await nativeChannel.invokeMethod<bool>(
              'checkReceiveDirectory', directory) ??
          false;
    }
    return Directory(directory).existsSync();
  }

  static Future<String> publishReceived(String source, String target,
      {String? requestId}) async {
    if (!Platform.isAndroid) return source;
    return (await nativeChannel.invokeMethod<String>('publishReceived', {
      'source': source,
      'target': target,
      if (requestId != null) 'request_id': requestId
    }))!;
  }

  static Future<void> setBusy(bool busy) async {
    if (Platform.isAndroid) await nativeChannel.invokeMethod('busy', busy);
  }

  static Future<void> setNearby(bool enabled) async {
    if (Platform.isAndroid) await nativeChannel.invokeMethod('nearby', enabled);
  }

  static Future<Map<String, dynamic>> radioRequirements() async {
    if (!Platform.isAndroid) return const {};
    return Map<String, dynamic>.from((await nativeChannel
            .invokeMapMethod<String, dynamic>('radioRequirements')) ??
        const {});
  }

  static Future<void> openRadioSettings(String setting) async {
    if (Platform.isAndroid) {
      await nativeChannel.invokeMethod('radioSettings', setting);
    } else if (Platform.isLinux) {
      if (setting == 'p2p_setup') {
        final executable = File(Platform.resolvedExecutable).parent.path;
        final installer = '$executable/setup-wifi-direct.sh';
        if (!File(installer).existsSync()) {
          throw const FileSystemException(
              'Không tìm thấy tiện ích thiết lập trong bản cài Croc.');
        }
        final result = await Process.run('pkexec', [installer],
            environment: hostEnvironment, includeParentEnvironment: false);
        if (result.exitCode != 0) {
          throw const FileSystemException(
              'Chưa cài được tiện ích. Cần quyền quản trị và các gói python3-dbus, python3-gi.');
        }
        return;
      }
      final panel = setting == 'bluetooth' ? 'bluetooth' : 'wifi';
      try {
        await Process.start('gnome-control-center', [panel],
            environment: hostEnvironment,
            includeParentEnvironment: false,
            mode: ProcessStartMode.detached);
      } on ProcessException {
        throw const FileSystemException(
            'Mở cài đặt hệ thống và bật Bluetooth/Wi-Fi cho Croc.');
      }
    } else if (Platform.isWindows) {
      final uri = setting == 'bluetooth'
          ? 'ms-settings:bluetooth'
          : 'ms-settings:network-wifi';
      try {
        await Process.start('explorer.exe', [uri],
            mode: ProcessStartMode.detached);
      } on ProcessException {
        throw const FileSystemException(
            'Mở Windows Settings và bật Bluetooth/Wi-Fi cho Croc.');
      }
    }
  }

  static Future<void> notifySavedOffer(String name) async {
    try {
      if (Platform.isLinux) {
        await Process.run(
            'notify-send',
            [
              'Croc',
              '$name muốn gửi tệp. Mở tab Croc → Thiết bị đã lưu để xác nhận.'
            ],
            environment: hostEnvironment,
            includeParentEnvironment: false);
      } else if (Platform.isAndroid) {
        await nativeChannel.invokeMethod('savedInboxNotification');
      } else if (Platform.isWindows) {
        await nativeChannel.invokeMethod('savedInboxNotification', name);
      }
    } on Object {
      /* The in-app inbox remains available without desktop notifications. */
    }
  }

  static Future<void> openFolder(String directory) async {
    if (Platform.isAndroid) {
      if (directory.startsWith('content://')) {
        await nativeChannel.invokeMethod('openReceiveDirectory', directory);
      } else {
        await nativeChannel.invokeMethod('exportDirectory', directory);
      }
    } else if (Platform.isWindows) {
      final normalized = directory.replaceAll('/', '\\');
      if (!Directory(normalized).existsSync()) {
        throw const FileSystemException('Không mở được thư mục.');
      }
      await Process.start('explorer.exe', [normalized],
          mode: ProcessStartMode.detached);
    } else {
      final result = await Process.run('xdg-open', [directory],
          environment: hostEnvironment, includeParentEnvironment: false);
      if (result.exitCode != 0) {
        throw const FileSystemException('Không mở được thư mục.');
      }
    }
  }
}

Future<List<selector.XFile>> openFiles() async {
  if (!Platform.isAndroid) return selector.openFiles();
  final paths = await nativeChannel.invokeListMethod<String>('pickFiles');
  return (paths ?? []).map(selector.XFile.new).toList();
}

Future<String?> getDirectoryPath({bool forSending = false}) async {
  if (!Platform.isAndroid) return selector.getDirectoryPath();
  if (forSending) return nativeChannel.invokeMethod<String>('pickDirectory');
  return nativeChannel.invokeMethod<String>('pickReceiveDirectory');
}
