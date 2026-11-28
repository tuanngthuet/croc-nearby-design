package com.tuanngthuet.croc_nearby_app

import org.junit.Assert.*
import org.junit.Test

class VideoTuningTest {
    @Test fun portraitUsesShortSideRatherThan720Tall() {
        assertEquals(1072 to 2400, VideoTuning.fit(1080,2400,1080,2560))
    }
    @Test fun landscape4KIsBoundedAndAligned() {
        assertEquals(1920 to 1072, VideoTuning.fit(3840,2160,1080,2560))
    }
    @Test fun hardwareAlignmentIsRespected() {
        val (w,h)=VideoTuning.fit(1440,3200,1080,2560,32)
        assertEquals(0,w%32);assertEquals(0,h%32)
        assertTrue(w<=1080 && h<=2560)
        assertTrue(kotlin.math.abs(w.toDouble()/h - 1440.0/3200)<.02)
    }
    @Test fun smallerDisplaysAreNotUpscaled() {
        assertEquals(640 to 480,VideoTuning.fit(640,480,1080,2560))
    }
}
