package com.tuanngthuet.croc_nearby_app

import android.content.Context
import android.content.Intent
import android.os.Handler
import android.os.Looper
import android.provider.Settings
import org.json.JSONArray
import org.json.JSONObject

/** Platform adapter: all authentication, permission state and transport are in Croc. */
class RemoteInputHost(private val context:Context) : AutoCloseable {
    private val handler=Handler(Looper.getMainLooper())
    private var enabled=false
    private var injected=false
    private val poll=object:Runnable {
        override fun run() {
            if(!enabled)return
            try {
                val state=JSONObject(NativeBridge.status())
                if(state.optString("state")=="streaming" && state.optBoolean("control_allowed") && state.optString("direction")=="send") {
                    if(!CrocInputService.available()){close();return}
                    val raw=NativeBridge.pollRemoteInput()
                    if(raw.isNotEmpty()){CrocInputService.inject(JSONArray(raw));injected=true}
                }else if(injected){CrocInputService.reset();injected=false}
            }catch(e:Exception){android.util.Log.w("CrocInput","Input stopped",e);close();return}
            handler.postDelayed(this,8)
        }
    }
    fun enable() {
        if(!CrocInputService.available()) {
            context.startActivity(Intent(Settings.ACTION_ACCESSIBILITY_SETTINGS).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
            error("Hãy bật dịch vụ Điều khiển Croc trong Trợ năng, sau đó quay lại cho phép điều khiển.")
        }
        if(enabled)return
        enabled=true;poll.run()
    }
    override fun close(){if(enabled)NativeBridge.revokeRemoteControl();enabled=false;handler.removeCallbacks(poll);CrocInputService.reset();injected=false}
}
