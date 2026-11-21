package com.tuanngthuet.croc_nearby_app

import android.Manifest
import android.app.Activity
import android.content.Intent
import android.content.Context
import android.content.pm.PackageManager
import android.media.MediaCodecList
import android.media.projection.MediaProjectionManager
import android.net.Uri
import android.net.wifi.WifiManager
import android.os.Build
import android.provider.OpenableColumns
import androidx.documentfile.provider.DocumentFile
import io.flutter.embedding.android.FlutterActivity
import io.flutter.embedding.engine.FlutterEngine
import io.flutter.embedding.engine.FlutterEngineCache
import io.flutter.plugin.common.MethodChannel
import java.io.File
import java.util.concurrent.Executors

class MainActivity : FlutterActivity() {
    companion object {
    @Volatile var savedForeground=false
    fun ensureSavedPlatform(context:Context) {synchronized(MainActivity::class.java){if(bluetooth==null)bluetooth=BluetoothPlatform(context.applicationContext);if(discoveryNetworks==null)discoveryNetworks=DiscoveryNetworks(context.applicationContext);discoveryNetworks!!.start()}}
    private const val ENGINE_CACHE = "croc-session"
    // The platform streams and pending permission replies belong to the
    // retained Flutter session, rather than to a particular Activity instance.
    private var worker = Executors.newSingleThreadExecutor()
    private var pending: MethodChannel.Result? = null
    private var exportSource: File? = null
    private var discoveryNetworks: DiscoveryNetworks? = null
    private var media: AndroidMedia? = null
    private var remoteInput: RemoteInputHost? = null
    private var textures: io.flutter.view.TextureRegistry? = null
    private var projectionReply: MethodChannel.Result? = null
    private var permissionReply: MethodChannel.Result? = null
    private var bluetooth: BluetoothPlatform? = null
    }

    override fun provideFlutterEngine(context: Context): FlutterEngine? =
        FlutterEngineCache.getInstance().get(ENGINE_CACHE)
    override fun shouldDestroyEngineWithHost(): Boolean = false

    override fun onResume() {
        super.onResume()
        savedForeground=true
        bluetooth?.refreshState()
        discoveryNetworks?.refresh()
        // Only the isolated fixture wakes an unsecured test screen. Credential
        // locks and the user's security settings remain under the user's control.
        if (packageName.endsWith(".fixture") &&
            applicationInfo.flags and android.content.pm.ApplicationInfo.FLAG_DEBUGGABLE != 0) {
            window.addFlags(android.view.WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
            setTurnScreenOn(true)
            val keyguard = getSystemService(Context.KEYGUARD_SERVICE) as android.app.KeyguardManager
            if (!keyguard.isKeyguardSecure) keyguard.requestDismissKeyguard(this, null)
        }
    }

    override fun popSystemNavigator():Boolean {
        if(NativeBridge.transferActive()) {
            moveTaskToBack(true)
            return true
        }
        return super.popSystemNavigator()
    }

    override fun configureFlutterEngine(engine: FlutterEngine) {
        if (!FlutterEngineCache.getInstance().contains(ENGINE_CACHE)) {
            super.configureFlutterEngine(engine)
            FlutterEngineCache.getInstance().put(ENGINE_CACHE, engine)
            if (worker.isShutdown) worker = Executors.newSingleThreadExecutor()
        }
        textures = engine.renderer
        MethodChannel(engine.dartExecutor.binaryMessenger, "croc/native").setMethodCallHandler { call, result ->
            try {
                when (call.method) {
                    "radioRequirements" -> {
                        fun granted(permission:String)=checkSelfPermission(permission)==PackageManager.PERMISSION_GRANTED
                        val bt=(getSystemService(Context.BLUETOOTH_SERVICE) as android.bluetooth.BluetoothManager).adapter
                        val btPermission=Build.VERSION.SDK_INT<31 || listOf(Manifest.permission.BLUETOOTH_SCAN,Manifest.permission.BLUETOOTH_CONNECT,Manifest.permission.BLUETOOTH_ADVERTISE).all{granted(it)}
                        val wifiPermission=if(Build.VERSION.SDK_INT>=33)granted(Manifest.permission.NEARBY_WIFI_DEVICES)else granted(Manifest.permission.ACCESS_FINE_LOCATION)
                        bluetooth?.refreshState()
                        result.success(mapOf("bluetooth_supported" to (bt!=null && packageManager.hasSystemFeature(PackageManager.FEATURE_BLUETOOTH_LE)),"bluetooth_permission" to btPermission,
                            "bluetooth_enabled" to (btPermission && bt?.isEnabled==true),
                            "wifi_permission" to wifiPermission,"wifi_enabled" to (getSystemService(WIFI_SERVICE) as WifiManager).isWifiEnabled,
                            "wifi_direct_supported" to packageManager.hasSystemFeature(PackageManager.FEATURE_WIFI_DIRECT),
                            "location_enabled" to (getSystemService(Context.LOCATION_SERVICE) as android.location.LocationManager).isLocationEnabled))
                    }
                    "radioSettings" -> {
                        val intent=when(call.arguments as String){
                            "bluetooth" -> if(Build.VERSION.SDK_INT<31 || checkSelfPermission(Manifest.permission.BLUETOOTH_CONNECT)==PackageManager.PERMISSION_GRANTED)Intent(android.bluetooth.BluetoothAdapter.ACTION_REQUEST_ENABLE)else Intent(android.provider.Settings.ACTION_BLUETOOTH_SETTINGS)
                            "wifi" -> Intent(android.provider.Settings.Panel.ACTION_WIFI)
                            "location" -> Intent(android.provider.Settings.ACTION_LOCATION_SOURCE_SETTINGS)
                            "permissions" -> Intent(android.provider.Settings.ACTION_APPLICATION_DETAILS_SETTINGS,Uri.parse("package:$packageName"))
                            else -> throw IllegalArgumentException("Unknown radio setting")
                        }
                        try{startActivity(intent)}catch(_:android.content.ActivityNotFoundException){startActivity(Intent(android.provider.Settings.ACTION_WIRELESS_SETTINGS))}
                        result.success(null)
                    }
                    "paths" -> {
                        worker.execute {
                            val expired=System.currentTimeMillis()-7L*24*60*60*1000
                            cacheDir.listFiles()?.filter{it.isDirectory && it.name.matches(Regex("send-[0-9]+")) && it.lastModified()<expired}?.forEach{it.deleteRecursively()}
                        }
                        val downloads = File(filesDir, "received").apply { mkdirs() }
                        result.success(mapOf("home" to filesDir.path, "config" to File(filesDir,"config").path,
                            "cache" to cacheDir.path, "downloads" to downloads.path,
                            "device_binding" to android.provider.Settings.Secure.getString(contentResolver,android.provider.Settings.Secure.ANDROID_ID),
                            "device_name" to (android.provider.Settings.Global.getString(contentResolver,"device_name")?.takeIf { it.isNotBlank() } ?: Build.MODEL)))
                    }
                    "savedInboxNotification" -> {SavedInboxService.notify(this,901,"Có thiết bị muốn gửi tệp","Mở tab Croc → Thiết bị đã lưu để xác nhận.");result.success(null)}
                    "keepAwake" -> {if(call.arguments==true)window.addFlags(android.view.WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)else window.clearFlags(android.view.WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);result.success(null)}
                    "foregroundActivity" -> {
                        check(applicationInfo.flags and android.content.pm.ApplicationInfo.FLAG_DEBUGGABLE!=0){"Test foreground action is disabled"}
                        startActivity(Intent(this,MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_REORDER_TO_FRONT or Intent.FLAG_ACTIVITY_SINGLE_TOP))
                        result.success(null)
                    }
                    "backgroundActivity" -> {
                        check(applicationInfo.flags and android.content.pm.ApplicationInfo.FLAG_DEBUGGABLE!=0){"Test background action is disabled"}
                        result.success(popSystemNavigator())
                    }
                    "recreateActivity" -> {result.success(null);window.decorView.post { recreate() }}
                    "platformDiagnostics" -> result.success(mapOf("bluetooth" to bluetooth?.diagnostics(),"workers" to Thread.getAllStackTraces().filter{it.key.name.startsWith("pool-") || it.key.name.startsWith("croc-")}.map{it.key.name+": "+it.value.take(8).joinToString("\n")}))
                    "resetWiFiDirectFixture" -> {
                        val expected=call.arguments as String
                        worker.execute {
                            val direct=WifiDirectPlatform(applicationContext)
                            try{direct.resetFixture(expected);runOnUiThread{result.success(null)}}
                            catch(e:Exception){runOnUiThread{result.error("test_recovery",e.message,null)}}
                            finally{direct.close()}
                        }
                    }
                    "attach" -> { NativeBridge.attach((call.arguments as Number).toLong());ensureSavedPlatform(applicationContext);result.success(null) }
                    "pickFiles" -> pick(Intent(Intent.ACTION_OPEN_DOCUMENT).apply { type="*/*"; addCategory(Intent.CATEGORY_OPENABLE); putExtra(Intent.EXTRA_ALLOW_MULTIPLE,true) }, 101, result)
                    "pickReceiveDirectory" -> pick(Intent(Intent.ACTION_OPEN_DOCUMENT_TREE).apply{
                        addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_GRANT_WRITE_URI_PERMISSION or Intent.FLAG_GRANT_PERSISTABLE_URI_PERMISSION)
                    },105,result)
                    "checkReceiveDirectory" -> {
                        val uri=Uri.parse(call.arguments as String)
                        val granted=contentResolver.persistedUriPermissions.any{it.uri==uri && it.isWritePermission && it.isReadPermission}
                        result.success(granted && DocumentFile.fromTreeUri(this,uri)?.canWrite()==true)
                    }
                    "publishReceived" -> {
                        val args=call.arguments as Map<*,*>
                        worker.execute{try{
                            val directory=SavedFilePublisher.publish(applicationContext,File(args["source"] as String),args["target"] as String,args["request_id"] as String?)
                            runOnUiThread{result.success(directory)}
                        }catch(e:Exception){runOnUiThread{result.error("save_failed",e.message,null)}}}
                    }
                    "openReceiveDirectory" -> {
                        if(call.arguments==android.provider.MediaStore.Downloads.EXTERNAL_CONTENT_URI.toString()){startActivity(Intent(android.app.DownloadManager.ACTION_VIEW_DOWNLOADS));result.success(null);return@setMethodCallHandler}
                        val tree=Uri.parse(call.arguments as String)
                        val document=android.provider.DocumentsContract.buildDocumentUriUsingTree(
                            tree,android.provider.DocumentsContract.getTreeDocumentId(tree))
                        startActivity(Intent(Intent.ACTION_VIEW).setDataAndType(document,"vnd.android.document/directory").addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION))
                        result.success(null)
                    }
                    "pickDirectory" -> pick(Intent(Intent.ACTION_OPEN_DOCUMENT_TREE), 102, result)
                    "exportDirectory" -> {
                        exportSource = File(call.arguments as String)
                        pick(Intent(Intent.ACTION_OPEN_DOCUMENT_TREE), 103, result)
                    }
                    "nearby" -> {
                        if (call.arguments == true) {
                            if (discoveryNetworks==null) discoveryNetworks = DiscoveryNetworks(applicationContext)
                            discoveryNetworks!!.start()
                            val permissions = (if(Build.VERSION.SDK_INT>=31) listOf(Manifest.permission.BLUETOOTH_SCAN,Manifest.permission.BLUETOOTH_CONNECT,Manifest.permission.BLUETOOTH_ADVERTISE) else emptyList()) + (if(Build.VERSION.SDK_INT>=33) listOf(Manifest.permission.NEARBY_WIFI_DEVICES,Manifest.permission.POST_NOTIFICATIONS) else listOf(Manifest.permission.ACCESS_FINE_LOCATION))
                            val missing=permissions.filter { checkSelfPermission(it)!=PackageManager.PERMISSION_GRANTED }
                            if(missing.isNotEmpty()) {permissionReply=result;requestPermissions(missing.toTypedArray(), 201);return@setMethodCallHandler}
                        }
                        bluetooth?.refreshState();result.success(null)
                    }
                    "busy" -> {
                        val service=Intent(this,TransferService::class.java)
                        if(call.arguments==true){window.addFlags(android.view.WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);startForegroundService(service)}else{window.clearFlags(android.view.WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);stopService(service)}
                        result.success(null)
                    }
                    "remoteControlEnable" -> {
                        if(remoteInput==null)remoteInput=RemoteInputHost(applicationContext)
                        if(call.arguments==true)remoteInput!!.enable() else remoteInput!!.close()
                        result.success(null)
                    }
                    "mediaProbe" -> {
                        val codecs=MediaCodecList(MediaCodecList.REGULAR_CODECS).codecInfos
                        val encode=codecs.any{it.isEncoder && it.supportedTypes.any{t->t.equals("video/avc",true)}}
                        val decode=codecs.any{!it.isEncoder && it.supportedTypes.any{t->t.equals("video/avc",true)}}
                        result.success(mapOf("available" to (encode && decode),"capture" to true,"reason" to if(encode&&decode) "" else "Thiếu codec H.264"))
                    }
                    "mediaCapture" -> {
                        if(projectionReply!=null) result.error("busy","Đang chờ quyền chia sẻ màn hình",null)
                        else { projectionReply=result; startActivityForResult((getSystemService(MEDIA_PROJECTION_SERVICE) as MediaProjectionManager).createScreenCaptureIntent(),104) }
                    }
                    "mediaView" -> {media?.close();media=AndroidMedia(applicationContext, textures!!);result.success(media!!.startDecoder())}
                    "mediaMetrics" -> result.success(mapOf("decoded_frames" to (media?.decodedFrames ?: 0L),"input_frames" to (media?.inputFrames ?: 0L),"width" to (media?.videoWidth ?: 1280),"height" to (media?.videoHeight ?: 720),"error" to media?.failure))
                    "mediaStop" -> {media?.close();media=null;stopService(Intent(this,ProjectionService::class.java));result.success(null)}
                    else -> result.notImplemented()
                }
            } catch(e:LinkageError) { result.error("native_unavailable",e.message,null) }
            catch(e:Exception) { result.error("native_error",e.message,null) }
        }
    }
    private fun pick(intent:Intent, code:Int, reply:MethodChannel.Result) {
        if(pending!=null){reply.error("busy","Trình chọn tệp đang mở",null);return}
        pending=reply;startActivityForResult(intent,code)
    }
    override fun onRequestPermissionsResult(code:Int,permissions:Array<out String>,results:IntArray){
        super.onRequestPermissionsResult(code,permissions,results)
        if(code==201){bluetooth?.refreshState();permissionReply?.success(null);permissionReply=null}
    }
    @Deprecated("Activity result interop for FlutterActivity")
    override fun onActivityResult(requestCode:Int,resultCode:Int,data:Intent?) {
        super.onActivityResult(requestCode,resultCode,data)
        if(requestCode==104) {
            val reply=projectionReply;projectionReply=null
            if(resultCode!=Activity.RESULT_OK || data==null){reply?.error("permission_denied","Bạn đã từ chối chia sẻ màn hình",null);NativeBridge.stopMedia();return}
            ProjectionService.start(this,resultCode,data);reply?.success(null);return
        }
        if(requestCode==105){
            val reply=pending ?: return;pending=null
            if(resultCode!=Activity.RESULT_OK || data?.data==null){reply.success(null);return}
            try{
                val uri=data.data!!
                contentResolver.takePersistableUriPermission(uri,data.flags and (Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_GRANT_WRITE_URI_PERMISSION))
                require(DocumentFile.fromTreeUri(this,uri)?.canWrite()==true){"Không thể ghi vào thư mục đã chọn"}
                reply.success(uri.toString())
            }catch(e:Exception){reply.error("folder_permission",e.message,null)}
            return
        }
        if(requestCode !in 101..103)return
        val reply=pending ?: return;pending=null
        val sourceToExport=exportSource;exportSource=null
        if(resultCode!=Activity.RESULT_OK || data==null){reply.success(if(requestCode==101) emptyList<String>() else null);return}
        worker.execute {
            var staging:File?=null
            try {
                val value:Any?=when(requestCode) {
                    101 -> {
                        val uris=if(data.clipData!=null) (0 until data.clipData!!.itemCount).map{data.clipData!!.getItemAt(it).uri} else listOfNotNull(data.data)
                        require(uris.size<=4096){"Tối đa 4096 mục"}
                        val root=File(cacheDir,"send-${System.nanoTime()}").apply{mkdirs()}
                        staging=root
                        uris.mapIndexed{index,uri ->
                            val slot=File(root,index.toString()).apply{mkdirs()}
                            val file=File(slot,safeName(displayName(uri)))
                            contentResolver.openInputStream(uri)!!.use{input->file.outputStream().use{output->input.copyTo(output,256*1024)}}
                            file.path
                        }
                    }
                    102 -> {
                        val source=DocumentFile.fromTreeUri(this,data.data!!) ?: error("Không mở được thư mục")
                        val root=File(cacheDir,"send-${System.nanoTime()}").apply{mkdirs()}
                        staging=root
                        importTree(source,File(root,safeName(source.name ?: "folder")),intArrayOf(0))
                        root.listFiles()!!.single().path
                    }
                    else -> {
                        val target=DocumentFile.fromTreeUri(this,data.data!!) ?: error("Không mở được đích")
                        val source=sourceToExport ?: error("Thiếu thư mục nguồn")
                        require(source.canonicalPath.startsWith(filesDir.canonicalPath+"/") || source.canonicalPath.startsWith((getExternalFilesDir(null) ?: filesDir).canonicalPath+"/")){"Thư mục ngoài vùng nhận"}
                        val dir=target.createDirectory("Croc-${System.currentTimeMillis()}") ?: error("Không tạo được thư mục")
                        source.listFiles()?.filter{!it.name.startsWith(".croc-")}?.forEach{exportTree(it,dir)}
                        null
                    }
                }
                runOnUiThread{reply.success(value)}
            }catch(e:Exception){staging?.deleteRecursively();runOnUiThread{reply.error("file_error",e.message,null)}}
        }
    }
    private fun safeName(value:String):String {
        require(value.isNotEmpty() && value!="." && value!=".." && !value.contains('/') && !value.contains('\\') && !value.contains('\u0000')){"Tên tệp không hợp lệ"}
        return value
    }
    private fun displayName(uri:Uri):String {
        contentResolver.query(uri,arrayOf(OpenableColumns.DISPLAY_NAME),null,null,null)?.use{if(it.moveToFirst())return it.getString(0)}
        return "file"
    }
    private fun importTree(source:DocumentFile,target:File,count:IntArray,depth:Int=0) {
        require(++count[0]<=4096 && depth<=64){"Thư mục quá lớn hoặc quá sâu"}
        if(source.isDirectory){target.mkdirs();source.listFiles().forEach{importTree(it,File(target,safeName(it.name ?: "file")),count,depth+1)}}
        else contentResolver.openInputStream(source.uri)!!.use{input->target.outputStream().use{input.copyTo(it,256*1024)}}
    }
    private fun exportTree(source:File,target:DocumentFile) {
        if(source.isDirectory){val dir=target.createDirectory(source.name) ?: error("Không tạo được thư mục");source.listFiles()?.forEach{exportTree(it,dir)}}
        else {val file=target.createFile("application/octet-stream",source.name) ?: error("Không tạo được tệp");source.inputStream().use{input->contentResolver.openOutputStream(file.uri)!!.use{input.copyTo(it,256*1024)}}}
    }
    override fun onPause(){savedForeground=false;super.onPause()}

    override fun onDestroy() {
        val retained = if (isFinishing) FlutterEngineCache.getInstance().get(ENGINE_CACHE) else null
        if(isFinishing){
            remoteInput?.close();remoteInput=null
            media?.close();media=null
            try{NativeBridge.stop();NativeBridge.destroy()}catch(_:LinkageError){}
            stopService(Intent(this,TransferService::class.java));stopService(Intent(this,ProjectionService::class.java))
            bluetooth?.close();bluetooth=null;discoveryNetworks?.close();discoveryNetworks=null
            pending=null;projectionReply=null;permissionReply=null;exportSource=null;textures=null
            worker.shutdown();FlutterEngineCache.getInstance().remove(ENGINE_CACHE)
        }
        super.onDestroy()
        retained?.destroy()
    }
}
