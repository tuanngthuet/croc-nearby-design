import 'dart:convert';
import 'package:croc_nearby_app/platform_files.dart';
import 'package:croc_nearby_app/transfers.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';

class NameTransfers extends Transfers {
  NameTransfers(super.preferences);
  @override
  void open() {}
}

void main() {
  test('legacy default follows the device name while a custom name is retained',
      () async {
    final original = AppPlatform.deviceName;
    addTearDown(() => AppPlatform.deviceName = original);
    AppPlatform.deviceName = 'Điện thoại Tuấn';
    for (final saved in <String?>[null, 'Croc Nearby', 'Máy làm việc']) {
      SharedPreferences.setMockInitialValues(
          {if (saved != null) 'device_name': saved});
      final transfers = NameTransfers(await SharedPreferences.getInstance());
      expect(transfers.deviceName,
          saved == 'Máy làm việc' ? saved : 'Điện thoại Tuấn');
      transfers.dispose();
    }
  });

  test('system names remain valid UTF8 within BLE discovery bounds', () {
    final name =
        AppPlatform.boundedDeviceName('Điện thoại 🐊 của Tuấn ${'ắ' * 60}');
    expect(utf8.encode(name).length, lessThanOrEqualTo(48));
    expect(utf8.decode(utf8.encode(name)), name);
    expect(name, startsWith('Điện thoại 🐊 của Tuấn'));
    expect(AppPlatform.boundedDeviceName('   '), isNotEmpty);
  });
}
