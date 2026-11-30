package com.tuanngthuet.croc_nearby_app

import org.junit.Assert.*
import org.junit.Test

class WifiDirectCredentialsTest {
    @Test fun missingAndBlankVendorFieldsUseTheConfiguredGroup() {
        val configured=WifiDirectCredentials.generate()
        for (value in listOf<String?>(null,"","   ")) {
            val observed=configured.observed(value,value)
            assertEquals(configured.ssid,observed.ssid)
            assertEquals(configured.password,observed.password)
        }
        assertFalse(configured.toString().contains(configured.password))
    }
    @Test fun generatedNamesAreValidUniqueAndIndependentOfOsDeviceNames() {
        val groups=(1..100).map{WifiDirectCredentials.generate()}
        assertEquals(100,groups.map{it.ssid}.toSet().size)
        assertTrue(groups.all{WifiDirectCredentials.validSSID(it.ssid) && it.ssid.toByteArray().size<=32 && it.password.length==32})
    }
    @Test fun invalidRemoteOffersAndUnknownRenamedGroupsAreRejected() {
        for (ssid in listOf(""," ","Croc","DIRECT-!!-Croc","DIRECT-ab-"+"á".repeat(20),"DIRECT-ab-\n")) {
            assertThrows(IllegalArgumentException::class.java){WifiDirectCredentials(ssid,"valid-password")}
        }
        for (password in listOf("","short","a".repeat(64),"non-ascii-✓")) {
            assertThrows(IllegalArgumentException::class.java){WifiDirectCredentials("DIRECT-ab-Croc",password)}
        }
        val configured=WifiDirectCredentials.generate()
        assertThrows(IllegalArgumentException::class.java){configured.observed("DIRECT-ab-other",null)}
        assertEquals("DIRECT-ab-other",configured.observed("DIRECT-ab-other","new-password").ssid)
    }
}
