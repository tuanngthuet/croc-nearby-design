package com.tuanngthuet.croc.inbox;

import android.content.Context;
import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.content.pm.PackageManager;
import android.os.Build;
import android.content.Intent;
import io.flutter.embedding.engine.plugins.FlutterPlugin;
import io.flutter.plugin.common.MethodChannel;
import org.json.JSONObject;
import java.util.Map;

/** Only hands background work to the existing Android foreground service. */
public final class CrocSavedInboxPlugin implements FlutterPlugin {
    private MethodChannel channel;
    @Override public void onAttachedToEngine(FlutterPluginBinding binding) {
        Context context = binding.getApplicationContext();
        channel = new MethodChannel(binding.getBinaryMessenger(), "croc/saved-inbox");
        channel.setMethodCallHandler((call, result) -> {
            if (!call.method.equals("wake")) { result.notImplemented(); return; }
            String token = call.argument("token");
            if (token != null) context.getSharedPreferences("croc-push", Context.MODE_PRIVATE)
                .edit().putString("token", token).apply();
            Map<String, Object> data = call.argument("data");
            Intent service = new Intent().setClassName(context.getPackageName(),
                "com.tuanngthuet.croc_nearby_app.SavedInboxService");
            if (data != null) service.putExtra("push_data", new JSONObject(data).toString());
            try { context.startForegroundService(service); result.success(null); }
            catch (RuntimeException e) {
                NotificationManager manager=context.getSystemService(NotificationManager.class);
                manager.createNotificationChannel(new NotificationChannel("croc-saved-inbox", "Thiết bị Croc đã lưu", NotificationManager.IMPORTANCE_DEFAULT));
                Intent open=context.getPackageManager().getLaunchIntentForPackage(context.getPackageName());
                if(open!=null && (Build.VERSION.SDK_INT<33 || context.checkSelfPermission("android.permission.POST_NOTIFICATIONS")==PackageManager.PERMISSION_GRANTED)) {
                    PendingIntent pending=PendingIntent.getActivity(context,0,open,PendingIntent.FLAG_IMMUTABLE|PendingIntent.FLAG_UPDATE_CURRENT);
                    manager.notify(901,new Notification.Builder(context,"croc-saved-inbox").setSmallIcon(android.R.drawable.stat_sys_download).setContentTitle("Croc").setContentText("Mở Croc để tiếp tục xử lý lời mời nhận tệp.").setContentIntent(pending).setAutoCancel(true).build());
                }
                result.success(null);
            }
        });
    }
    @Override public void onDetachedFromEngine(FlutterPluginBinding binding) {
        channel.setMethodCallHandler(null); channel = null;
    }
}
