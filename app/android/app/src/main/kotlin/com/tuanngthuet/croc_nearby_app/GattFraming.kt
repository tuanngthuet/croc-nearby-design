package com.tuanngthuet.croc_nearby_app

/** Croc framing, independent of ATT role. Old OPEN remains valid at MTU 23. */
internal object GattFraming {
    const val LEGACY = 20
    const val MAX = 512
    // Keep control PDUs inside one 251-byte LE data packet. Redmi Android 12
    // failed TLS as a client with 512-byte PDUs against BlueZ 5.64 at MTU 517.
    // This bounds that path; Linux-initiated failures still need investigation.
    // The negotiated MTU can stay larger; file payloads use Wi-Fi Direct.
    const val CONTROL = 244
    fun limit(mtu: Int): Int = (mtu.coerceAtLeast(23) - 3).coerceAtMost(MAX)
    fun open(size: Int): ByteArray {
        require(size in LEGACY..MAX)
        return byteArrayOf(1, size.toByte(), (size shr 8).toByte())
    }
    fun offered(frame: ByteArray, mtu: Int): Int {
        require(frame.isNotEmpty() && frame[0].toInt() == 1)
        if (frame.size == 1) return LEGACY
        require(frame.size == 3)
        val size = (frame[1].toInt() and 255) or ((frame[2].toInt() and 255) shl 8)
        require(size in LEGACY..MAX)
        return minOf(size, limit(mtu))
    }
}
