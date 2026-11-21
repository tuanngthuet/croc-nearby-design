package com.tuanngthuet.croc_nearby_app

import java.nio.ByteBuffer

object NativeBridge {
    init { System.loadLibrary("croc_engine"); System.loadLibrary("croc_native") }
    external fun attach(handle: Long)
    external fun push(buffer: ByteBuffer, length: Int, pts: Long, flags: Int): Boolean
    external fun read(buffer: ByteBuffer, metadata: LongArray): Int
    external fun status(): String
    external fun savedWake(token:String):Boolean
    external fun savedBackground(config:String):Boolean
    external fun savedCommand(command:String):String
    external fun savedStatus():String
    external fun pollRemoteInput(): String
    external fun revokeRemoteControl()
    external fun videoFormat(width:Int,height:Int):Boolean
    external fun stopMedia()
    external fun stop()
    external fun destroy()
    external fun platformPoll(): String
    external fun platformReply(value: String)
    external fun discoveryNetworks(value: String)
    external fun bluetoothState(value: String)
    external fun bleSessionState(value: String)
    external fun wifiDirectState(value: String)
    external fun observeBLE(value: String)
    external fun transferActive(): Boolean
}
