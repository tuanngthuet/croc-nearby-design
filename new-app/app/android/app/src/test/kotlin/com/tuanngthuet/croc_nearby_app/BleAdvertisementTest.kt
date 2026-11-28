package com.tuanngthuet.croc_nearby_app

import org.junit.Assert.*
import org.junit.Test

class BleAdvertisementTest {
    @Test fun matchesGoGoldenAndLegacyBudget() {
        val golden=byteArrayOf(1,1,0,0x11,0x22,0x33,0x44,0x55,0x66,0x77)
        assertArrayEquals(golden,BleAdvertisement.encode("0011223344556677",true))
        assertEquals(BleAdvertisement.Beacon("0011223344556677",true),BleAdvertisement.decode(golden))
        assertTrue(golden.size+18+3<=31)
    }
    @Test fun ignoresUnknownOrMalformedVersions() {
        assertNull(BleAdvertisement.decode(null))
        assertNull(BleAdvertisement.decode(byteArrayOf(1)))
        assertNull(BleAdvertisement.decode(ByteArray(10).apply { this[0]=2 }))
        assertNull(BleAdvertisement.decode(ByteArray(10).apply { this[0]=1;this[1]=2 }))
    }
    @Test(expected=IllegalArgumentException::class) fun rejectsInvalidToken() {
        BleAdvertisement.encode("not-a-token",true)
    }
}
