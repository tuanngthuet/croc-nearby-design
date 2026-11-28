package com.tuanngthuet.croc_nearby_app

import org.junit.Assert.assertEquals
import org.junit.Assert.assertThrows
import org.junit.Test

class GattFramingTest {
    @Test fun mtuBoundsAndLegacyCompatibility() {
        assertEquals(20, GattFraming.limit(0))
        assertEquals(20, GattFraming.limit(23))
        assertEquals(244, GattFraming.limit(247))
        assertEquals(512, GattFraming.limit(517))
        assertEquals(20, GattFraming.offered(byteArrayOf(1), 517))
        assertEquals(244, GattFraming.offered(GattFraming.open(512), 247))
        for (size in listOf(20, 244, 512)) {
            assertEquals(size, GattFraming.offered(GattFraming.open(size), 517))
        }
    }
    @Test fun malformedAndUnboundedOffersAreRejected() {
        for (frame in listOf(byteArrayOf(), byteArrayOf(2), byteArrayOf(1, 20), byteArrayOf(1, 19, 0), byteArrayOf(1, 1, 2))) {
            assertThrows(IllegalArgumentException::class.java) { GattFraming.offered(frame, 517) }
        }
    }
}
