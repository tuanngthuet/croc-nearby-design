package com.tuanngthuet.croc_nearby_app

import android.content.Context
import android.hardware.display.DisplayManager
import android.hardware.display.VirtualDisplay
import android.media.MediaCodec
import android.media.MediaCodecInfo
import android.media.MediaFormat
import android.media.projection.MediaProjection
import android.os.Bundle
import android.view.Surface
import io.flutter.view.TextureRegistry
import org.json.JSONObject
import java.nio.ByteBuffer
import java.util.concurrent.atomic.AtomicBoolean

/** Encoded H.264 crosses JNI; decoded pixels stay on a native Surface. */
class AndroidMedia(private val context:Context,private val textures:TextureRegistry?=null) : AutoCloseable {
    private val running=AtomicBoolean(false)
    private val wifiLocks=ArrayList<android.net.wifi.WifiManager.WifiLock>()
    private fun holdMediaWifi() {
        val wifi=context.applicationContext.getSystemService(Context.WIFI_SERVICE) as android.net.wifi.WifiManager
        try {
            // Latency lock applies to the visible viewer; high-performance mode
            // also covers Android 10-13 capture while another app is in front.
            for(mode in listOf(android.net.wifi.WifiManager.WIFI_MODE_FULL_HIGH_PERF,android.net.wifi.WifiManager.WIFI_MODE_FULL_LOW_LATENCY)) {
                @Suppress("DEPRECATION") val lock=wifi.createWifiLock(mode,"croc-media")
                lock.setReferenceCounted(false);lock.acquire();wifiLocks.add(lock)
            }
        }catch(e:Exception){android.util.Log.w("CrocMedia","Wi-Fi latency mode unavailable: ${e.message}")}
    }
    private var thread:Thread?=null
    private var texture:TextureRegistry.SurfaceProducer?=null
    private var codec:MediaCodec?=null
    private var surface:Surface?=null
    private var display:VirtualDisplay?=null
    private var projection:MediaProjection?=null
    @Volatile var decodedFrames=0L
        private set
    @Volatile var failure:String?=null
        private set
    @Volatile var inputFrames=0L
        private set
    @Volatile var videoWidth=1280
        private set
    @Volatile var videoHeight=720
        private set

    fun startDecoder():Long {
        val entry=textures!!.createSurfaceProducer();texture=entry
        entry.setSize(1280,720)
        surface=entry.surface
        entry.setCallback(object:TextureRegistry.SurfaceProducer.Callback {
            override fun onSurfaceCleanup(){if(running.get()){failure="Bề mặt video đã bị hệ điều hành thu hồi";running.set(false);NativeBridge.stopMedia()}}
        })
        val decoder=MediaCodec.createDecoderByType("video/avc");codec=decoder
        val format=MediaFormat.createVideoFormat("video/avc",1280,720)
        format.setInteger(MediaFormat.KEY_MAX_INPUT_SIZE,4*1024*1024)
        format.setInteger(MediaFormat.KEY_PRIORITY,0)
        if(android.os.Build.VERSION.SDK_INT>=30 && decoder.codecInfo.getCapabilitiesForType("video/avc").isFeatureSupported(MediaCodecInfo.CodecCapabilities.FEATURE_LowLatency))
            format.setInteger(MediaFormat.KEY_LOW_LATENCY,1)

        holdMediaWifi()
        running.set(true)
        thread=Thread({
            val buffer=ByteBuffer.allocateDirect(4*1024*1024)
            val metadata=LongArray(2)
            val info=MediaCodec.BufferInfo()
            var pending=0
            var configured=false
            try {
                val until=System.currentTimeMillis()+3000
                var stream=JSONObject(NativeBridge.status())
                while(running.get() && stream.optInt("video_width")==0 && System.currentTimeMillis()<until){Thread.sleep(5);stream=JSONObject(NativeBridge.status())}
                val width=stream.optInt("video_width",1280).takeIf{it>0} ?: 1280
                val height=stream.optInt("video_height",720).takeIf{it>0} ?: 720
                format.setInteger(MediaFormat.KEY_WIDTH,width);format.setInteger(MediaFormat.KEY_HEIGHT,height)
                entry.setSize(width,height)
                decoder.configure(format,entry.surface,null,0);decoder.start()
                while(running.get()) {
                    if(pending==0) {
                        buffer.clear()
                        pending=NativeBridge.read(buffer,metadata)
                    }
                    if(pending>0) {
                        val index=decoder.dequeueInputBuffer(5000)
                        if(index>=0) {
                            val config=if(!configured)parameterSets(buffer,pending)else null
                            if(!configured && config!=null) {
                                android.util.Log.i("CrocMedia","Configure H264 decoder: ${config.size} bytes of SPS/PPS")
                                decoder.getInputBuffer(index)!!.apply{clear();put(config)}
                                decoder.queueInputBuffer(index,0,config.size,metadata[0],MediaCodec.BUFFER_FLAG_CODEC_CONFIG)
                                configured=true
                            }else{
                                buffer.position(0);buffer.limit(pending)
                                decoder.getInputBuffer(index)!!.apply{clear();put(buffer)}
                                decoder.queueInputBuffer(index,0,pending,metadata[0],if(metadata[1].toInt() and 2!=0) MediaCodec.BUFFER_FLAG_CODEC_CONFIG else 0)
                                inputFrames++;pending=0
                            }
                        }
                    }
                    var out=decoder.dequeueOutputBuffer(info,0)
                    while(out>=0){decoder.releaseOutputBuffer(out,true);decodedFrames++;if(decodedFrames==1L)android.util.Log.i("CrocMedia","First decoded frame");out=decoder.dequeueOutputBuffer(info,0)}
                    if(out==MediaCodec.INFO_OUTPUT_FORMAT_CHANGED) {
                        val f=decoder.outputFormat
                        android.util.Log.i("CrocMedia","Decoded dimensions ${f.getInteger(MediaFormat.KEY_WIDTH)} x ${f.getInteger(MediaFormat.KEY_HEIGHT)}")
                        videoWidth=if(f.containsKey("crop-right")&&f.containsKey("crop-left"))f.getInteger("crop-right")-f.getInteger("crop-left")+1 else f.getInteger(MediaFormat.KEY_WIDTH)
                        videoHeight=if(f.containsKey("crop-bottom")&&f.containsKey("crop-top"))f.getInteger("crop-bottom")-f.getInteger("crop-top")+1 else f.getInteger(MediaFormat.KEY_HEIGHT)
                        entry.setSize(videoWidth,videoHeight)
                        val target=entry.surface
                        if(surface!==target){decoder.setOutputSurface(target);surface=target}
                    }
                    if(JSONObject(NativeBridge.status()).optString("state")=="off")break
                    if(pending==0)Thread.sleep(3)
                }
            }catch(e:Exception){failure="${e.javaClass.simpleName}: ${e.message ?: "Lỗi giải mã video"}";android.util.Log.e("CrocMedia","Decode failed",e);NativeBridge.stopMedia()}
            finally {running.set(false)}
        },"croc-h264-decode").apply{start()}
        return entry.id()
    }
    private fun parameterSets(buffer:ByteBuffer,size:Int):ByteArray? {
        val starts=ArrayList<Pair<Int,Int>>()
        var i=0
        while(i+3<size){
            if(buffer.get(i).toInt()==0 && buffer.get(i+1).toInt()==0){
                if(buffer.get(i+2).toInt()==1){starts.add(i to i+3);i+=3;continue}
                if(i+4<size && buffer.get(i+2).toInt()==0 && buffer.get(i+3).toInt()==1){starts.add(i to i+4);i+=4;continue}
            };i++
        }
        val parts=ArrayList<ByteArray>()
        var found=0
        for(index in starts.indices){
            val (start,header)=starts[index];val type=buffer.get(header).toInt() and 31
            val bit=if(type==7)1 else if(type==8)2 else 0
            if(bit!=0 && found and bit==0){val end=if(index+1<starts.size)starts[index+1].first else size;if(end-start>64*1024)return null;val bytes=ByteArray(end-start);val copy=buffer.duplicate();copy.position(start);copy.get(bytes);parts.add(bytes);found=found or bit;if(found==3)break}
        }
        if(parts.size<2)return null
        return parts.fold(ByteArray(0)){a,b->a+b}
    }

    fun startEncoder(capture:MediaProjection) {
        projection=capture
        val metrics=android.util.DisplayMetrics()
        @Suppress("DEPRECATION")
        (context.getSystemService(Context.WINDOW_SERVICE) as android.view.WindowManager).defaultDisplay.getRealMetrics(metrics)
        val tuning=JSONObject(NativeBridge.status())
        val encoder=MediaCodec.createEncoderByType("video/avc");codec=encoder
        val caps=encoder.codecInfo.getCapabilitiesForType("video/avc")
        val (width,height)=VideoTuning.size(metrics.widthPixels,metrics.heightPixels,
            tuning.optInt("max_short",1080),tuning.optInt("max_long",2560),requireNotNull(caps.videoCapabilities){"Encoder không có video capabilities"})
        val bitrate=tuning.optInt("target_bitrate",8_000_000)
        fun basic()=MediaFormat.createVideoFormat("video/avc",width,height).apply {
            setInteger(MediaFormat.KEY_COLOR_FORMAT,MediaCodecInfo.CodecCapabilities.COLOR_FormatSurface)
            setInteger(MediaFormat.KEY_BIT_RATE,bitrate)
            setInteger(MediaFormat.KEY_FRAME_RATE,tuning.optInt("fps",30))
            setInteger(MediaFormat.KEY_I_FRAME_INTERVAL,4)
        }
        val format=basic().apply {
            setInteger(MediaFormat.KEY_PRIORITY,0)
            setInteger(MediaFormat.KEY_MAX_B_FRAMES,0)
            setInteger(MediaFormat.KEY_PREPEND_HEADER_TO_SYNC_FRAMES,1)
            setLong(MediaFormat.KEY_REPEAT_PREVIOUS_FRAME_AFTER,200_000L)
            if(android.os.Build.VERSION.SDK_INT>=30)setInteger(MediaFormat.KEY_LATENCY,1)
            if(caps.profileLevels.any{it.profile==MediaCodecInfo.CodecProfileLevel.AVCProfileHigh})
                setInteger(MediaFormat.KEY_PROFILE,MediaCodecInfo.CodecProfileLevel.AVCProfileHigh)
            if(caps.encoderCapabilities?.isBitrateModeSupported(MediaCodecInfo.EncoderCapabilities.BITRATE_MODE_VBR)==true)
                setInteger(MediaFormat.KEY_BITRATE_MODE,MediaCodecInfo.EncoderCapabilities.BITRATE_MODE_VBR)
        }
        try { encoder.configure(format,null,null,MediaCodec.CONFIGURE_FLAG_ENCODE) }
        catch(e:Exception){encoder.reset();encoder.configure(basic(),null,null,MediaCodec.CONFIGURE_FLAG_ENCODE)}
        android.util.Log.i("CrocMedia","Encoder ${encoder.name}: ${width}x${height}, $bitrate bps")
        surface=encoder.createInputSurface();encoder.start()
        capture.registerCallback(object:MediaProjection.Callback(){override fun onStop(){running.set(false);NativeBridge.stopMedia()}},android.os.Handler(android.os.Looper.getMainLooper()))
        display=capture.createVirtualDisplay("Croc",width,height,metrics.densityDpi,DisplayManager.VIRTUAL_DISPLAY_FLAG_AUTO_MIRROR,surface,null,null)
        holdMediaWifi()
        running.set(true)
        thread=Thread({
            val info=MediaCodec.BufferInfo()
            var config=ByteArray(0)
            val access=ByteBuffer.allocateDirect(4*1024*1024)
            var firstPts=-1L
            var lastKeyRequest=0L
            var currentBitrate=bitrate
            try {
                check(NativeBridge.videoFormat(width,height)){"Không gửi được định dạng video"}
                while(running.get()) {
                    val status=JSONObject(NativeBridge.status())
                    if(status.optString("state")=="off")break
                    val target=status.optInt("target_bitrate",8_000_000).coerceIn(1_000_000,20_000_000)
                    if(target!=currentBitrate){encoder.setParameters(Bundle().apply{putInt(MediaCodec.PARAMETER_KEY_VIDEO_BITRATE,target)});currentBitrate=target}
                    if(status.optBoolean("keyframe_requested") && System.currentTimeMillis()-lastKeyRequest>200){encoder.setParameters(Bundle().apply{putInt(MediaCodec.PARAMETER_KEY_REQUEST_SYNC_FRAME,0)});lastKeyRequest=System.currentTimeMillis()}
                    val index=encoder.dequeueOutputBuffer(info,10000)
                    if(index>=0) {
                        val out=encoder.getOutputBuffer(index)!!
                        out.position(info.offset);out.limit(info.offset+info.size)
                        if(info.flags and MediaCodec.BUFFER_FLAG_CODEC_CONFIG!=0) {config=ByteArray(info.size);out.get(config)}
                        else if(info.size>0) {
                            val key=info.flags and MediaCodec.BUFFER_FLAG_KEY_FRAME!=0
                            access.clear()
                            if(key && parameterSets(out.slice(),info.size)==null)access.put(config)
                            access.put(out)
                            if(firstPts<0)firstPts=info.presentationTimeUs
                            NativeBridge.push(access,access.position(),info.presentationTimeUs-firstPts,if(key)1 else 0)
                        }
                        encoder.releaseOutputBuffer(index,false)
                    } else if(index==MediaCodec.INFO_OUTPUT_FORMAT_CHANGED) {
                        val output=encoder.outputFormat
                        val parts=ArrayList<ByteArray>()
                        for(name in listOf("csd-0","csd-1"))output.getByteBuffer(name)?.duplicate()?.let{b->ByteArray(b.remaining()).also{b.get(it);parts.add(it)}}
                        if(parts.isNotEmpty())config=parts.fold(ByteArray(0)){a,b->a+b}
                    }
                }
            }catch(e:Exception){android.util.Log.e("CrocMedia","Capture failed",e);NativeBridge.stopMedia()}
            finally{running.set(false)}
        },"croc-h264-encode").apply{start()}
    }
    override fun close() {
        running.set(false)
        for(lock in wifiLocks){try{if(lock.isHeld)lock.release()}catch(_:Exception){}}
        wifiLocks.clear()
        thread?.let{if(it!=Thread.currentThread())it.join(1500)};thread=null
        display?.release();display=null
        projection?.stop();projection=null
        try{codec?.stop()}catch(_:Exception){}
        codec?.release();codec=null
        if(texture==null)surface?.release();surface=null
        texture?.setCallback(null);texture?.release();texture=null
    }
}
