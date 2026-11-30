package com.tuanngthuet.croc_nearby_app

/** Legacy Service Data payload, shared wire format with discovery/ble.go.
 * 18-byte UUID/AD overhead + 3-byte Flags + 10 bytes = 31 bytes.
 * This rotating discovery token is not an identity or encryption key. */
internal object BleAdvertisement {
    const val VERSION = 1
    const val SIZE = 10
    data class Beacon(val token: String, val wifiDirect: Boolean)
    fun encode(token: String, wifiDirect: Boolean): ByteArray {
        require(token.length == 16 && token.all { it in "0123456789abcdefABCDEF" })
        return byteArrayOf(VERSION.toByte(), if (wifiDirect) 1 else 0) +
            ByteArray(8) { token.substring(it * 2, it * 2 + 2).toInt(16).toByte() }
    }
    fun decode(bytes: ByteArray?): Beacon? {
        if (bytes == null || bytes.size != SIZE || bytes[0].toInt() != VERSION ||
            (bytes[1].toInt() and 0xfe) != 0) return null
        return Beacon(bytes.drop(2).joinToString("") { "%02x".format(it.toInt() and 0xff) },
            bytes[1].toInt() and 1 != 0)
    }
}
