package com.tuanngthuet.croc_nearby_app

import android.content.ContentValues
import android.content.Context
import android.net.Uri
import android.os.Environment
import android.provider.MediaStore
import androidx.documentfile.provider.DocumentFile
import java.io.File
import java.nio.file.Files
import org.json.JSONObject

/** Only OS storage integration lives here. Croc owns authentication/transfer. */
object SavedFilePublisher {
    private val completed = LinkedHashMap<String, String>()

    @Synchronized fun publish(context: Context, source: File, target: String, request: String? = null): String {
        completed[source.path]?.let { return it }
        val root = File(context.filesDir, "received").canonicalFile
        require(source.isDirectory && source.canonicalPath.startsWith(root.path + "/")) { "Thư mục nhận không hợp lệ" }
        val entries = source.walkTopDown().filter { it != source && !it.relativeTo(source).path.split('/').any { part -> part.startsWith(".croc-") } }.toList()
        require(entries.size <= 100000 && entries.none { Files.isSymbolicLink(it.toPath()) || !it.canonicalPath.startsWith(source.canonicalPath + "/") }) { "Nội dung nhận không hợp lệ" }
        val group = "Croc-${System.currentTimeMillis()}-${source.name}"
        val resolver = context.contentResolver
        val created = ArrayList<Uri>()
        var folder: DocumentFile? = null
        val result: String
        try {
            if (target.startsWith("content://") && target != MediaStore.Downloads.EXTERNAL_CONTENT_URI.toString()) {
                val tree = DocumentFile.fromTreeUri(context, Uri.parse(target)) ?: error("Thư mục lưu không còn truy cập được")
                require(tree.canWrite()) { "Hãy chọn lại thư mục lưu" }
                folder = tree.createDirectory(group) ?: error("Không tạo được thư mục nhận")
                val directories = hashMapOf("" to folder!!)
                for (file in entries) {
                    val relative = file.relativeTo(source).path
                    val parent = directories[file.relativeTo(source).parent ?: ""] ?: error("Thư mục cha không hợp lệ")
                    if (file.isDirectory) directories[relative] = parent.createDirectory(file.name) ?: error("Không tạo được thư mục")
                    else {
                        val dest = parent.createFile("application/octet-stream", file.name) ?: error("Không tạo được tệp")
                        file.inputStream().use { input -> resolver.openOutputStream(dest.uri)!!.use { input.copyTo(it, 256 * 1024) } }
                    }
                }
                result = target
            } else {
                val files = entries.filter { it.isFile }
                require(files.isNotEmpty()) { "Chọn thư mục lưu để xuất thư mục rỗng" }
                for (file in files) {
                    val parent = file.relativeTo(source).parent?.let { "/$it" } ?: ""
                    val values = ContentValues().apply {
                        put(MediaStore.MediaColumns.DISPLAY_NAME, file.name)
                        put(MediaStore.MediaColumns.MIME_TYPE, "application/octet-stream")
                        put(MediaStore.MediaColumns.RELATIVE_PATH, "${Environment.DIRECTORY_DOWNLOADS}/Croc/$group$parent")
                        put(MediaStore.MediaColumns.IS_PENDING, 1)
                    }
                    val uri = resolver.insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, values) ?: error("Không tạo được tệp tải xuống")
                    created.add(uri)
                    file.inputStream().use { input -> resolver.openOutputStream(uri)!!.use { input.copyTo(it, 256 * 1024) } }
                }
                for (uri in created) resolver.update(uri, ContentValues().apply { put(MediaStore.MediaColumns.IS_PENDING, 0) }, null, null)
                result = MediaStore.Downloads.EXTERNAL_CONTENT_URI.toString()
            }
            if (request != null) {
                val response = JSONObject(NativeBridge.savedCommand(JSONObject().put("operation", "published").put("request_id", request).put("directory", result).toString()))
                require(response.optBoolean("ok")) { "Chưa ghi được kết quả lưu" }
            }
            completed[source.path] = result
            while (completed.size > 64) completed.remove(completed.keys.first())
            source.deleteRecursively()
            return result
        } catch (e: Exception) {
            folder?.delete()
            created.forEach { runCatching { resolver.delete(it, null, null) } }
            throw e
        }
    }

    fun publishBackground(context: Context, state: JSONObject) {
        val jobs = state.optJSONArray("jobs") ?: return
        val target = context.getSharedPreferences("FlutterSharedPreferences", Context.MODE_PRIVATE).getString("flutter.destination", "") ?: ""
        for (i in 0 until jobs.length()) {
            val job = jobs.getJSONObject(i)
            if (!job.optBoolean("incoming") || job.optBoolean("published") || job.optString("state") !in listOf("received", "completed")) continue
            val request = job.getString("request_id")
            try {
                if (job.optString("kind") == "text") NativeBridge.savedCommand(JSONObject().put("operation", "published").put("request_id", request).toString())
                else publish(context, File(job.getString("staging_directory")), target, request)
            } catch (e: Exception) {
                NativeBridge.savedCommand(JSONObject().put("operation", "publication_failed").put("request_id", request).put("text", e.message ?: "Chưa lưu được tệp").toString())
            }
        }
    }
}
