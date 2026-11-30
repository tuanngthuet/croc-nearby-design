import 'package:croc_nearby_app/radio_requirements.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  const ready = <String, dynamic>{
    'bluetooth_supported': true,
    'bluetooth_permission': true,
    'bluetooth_enabled': true,
    'wifi_permission': true,
    'wifi_enabled': true,
    'wifi_direct_supported': true,
    'location_enabled': true
  };
  test(
      'Android identifies all three disabled switches even after permissions are granted',
      () {
    final issues = radioRequirements(android: true, native: {
      ...ready,
      'bluetooth_enabled': false,
      'wifi_enabled': false,
      'location_enabled': false
    });
    expect(issues.map((issue) => issue.id), ['bluetooth', 'wifi', 'location']);
    expect(
        issues.map((issue) => issue.action), ['bluetooth', 'wifi', 'location']);
    expect(issues.singleWhere((issue) => issue.id == 'wifi').description,
        contains('không cần kết nối router'));
  });
  test('permission denial is not mislabeled as Bluetooth switched off', () {
    final issues = radioRequirements(android: true, native: {
      ...ready,
      'bluetooth_permission': false,
      'bluetooth_enabled': false,
      'wifi_permission': false
    });
    expect(issues.map((issue) => issue.id), ['permissions']);
    expect(issues.single.action, 'permissions');
  });
  test(
      'Wi-Fi Direct is ready without requiring an Internet or router connection',
      () {
    expect(radioRequirements(android: true, native: ready), isEmpty);
  });
  test('Linux reports disabled radios without asking for Android location', () {
    final issues = radioRequirements(
        android: false,
        native: {},
        bluetoothRadio: 'radio_off',
        wifiDirect: 'radio_off');
    expect(issues.map((issue) => issue.id), ['bluetooth', 'wifi']);
  });
  test('hardware rfkill is distinguished from a software Wi-Fi switch', () {
    final issues = radioRequirements(
        android: false,
        native: {},
        bluetoothRadio: 'available',
        wifiDirect: 'hardware_blocked');
    expect(issues.single.id, 'wifi_hardware');
    expect(issues.single.action, isNull);
  });
  test('partial BLE sessions do not claim both roles are ready', () {
    final scan =
        radioRequirements(android: true, native: ready, ble: 'scan_only');
    expect(scan.single.id, 'ble_advertising');
    expect(scan.single.action, 'retry');
    expect(scan.single.blocking, isFalse);
    final advertise =
        radioRequirements(android: true, native: ready, ble: 'advertise_only');
    expect(advertise.single.id, 'ble_scanning');
    expect(advertise.single.action, isNull);
    expect(advertise.single.blocking, isFalse);
  });
  test('missing Linux DHCP server limits hosting without blocking Android GO',
      () {
    final issues = radioRequirements(
        android: false,
        native: {},
        bluetoothRadio: 'available',
        ble: 'available',
        wifiDirect: 'available',
        wifiDirectHost: 'missing_dhcp_server');
    expect(issues.single.id, 'p2p_dhcp');
    expect(issues.single.blocking, isFalse);
  });
  test('Linux distinguishes an unchecked helper from a known empty P2P name',
      () {
    final unchecked = radioRequirements(
        android: false,
        native: {},
        wifiDirect: 'available',
        wifiDirectName: 'helper_missing');
    expect(unchecked.single.id, 'p2p_name_helper');
    expect(unchecked.single.blocking, isFalse);
    final missing = radioRequirements(
        android: false,
        native: {},
        wifiDirect: 'available',
        wifiDirectName: 'missing_name');
    expect(missing.single.id, 'p2p_name');
    expect(missing.single.blocking, isTrue);
    expect(missing.single.action, 'retry');
  });
}
