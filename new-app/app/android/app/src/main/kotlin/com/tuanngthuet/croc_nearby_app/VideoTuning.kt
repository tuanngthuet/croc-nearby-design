// Sizing/profile strategy adapted from AirHand, MIT (LICENSE.airhand).
package com.tuanngthuet.croc_nearby_app

import android.media.MediaCodecInfo
import kotlin.math.max
import kotlin.math.min

object VideoTuning {
    fun fit(width:Int,height:Int,maxShort:Int,maxLong:Int,alignment:Int=16):Pair<Int,Int> {
        require(width>0 && height>0 && maxShort>0 && maxLong>0)
        val a=max(2,alignment)
        val scale=minOf(1.0,maxShort.toDouble()/min(width,height),maxLong.toDouble()/max(width,height))
        fun align(value:Double)=max(a,(value/a).toInt()*a)
        return align(width*scale) to align(height*scale)
    }
    fun size(width:Int,height:Int,short:Int,long:Int,caps:MediaCodecInfo.VideoCapabilities):Pair<Int,Int> {
        val alignment=maxOf(16,caps.widthAlignment,caps.heightAlignment)
        var (w,h)=fit(width,height,short,long,alignment)
        repeat(30) {
            if(caps.isSizeSupported(w,h))return w to h
            w=max(alignment,(w*.9/alignment).toInt()*alignment);h=max(alignment,(h*.9/alignment).toInt()*alignment)
        }
        error("Encoder không hỗ trợ kích thước màn hình")
    }
}
