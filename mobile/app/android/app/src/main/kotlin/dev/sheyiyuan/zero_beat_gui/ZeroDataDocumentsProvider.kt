package dev.sheyiyuan.zero_beat_gui

import android.database.Cursor
import android.database.MatrixCursor
import android.os.CancellationSignal
import android.os.Handler
import android.os.Looper
import android.os.ParcelFileDescriptor
import android.provider.DocumentsContract
import android.provider.DocumentsContract.Document
import android.provider.DocumentsContract.Root
import android.provider.DocumentsProvider
import android.webkit.MimeTypeMap
import java.io.File
import java.io.FileNotFoundException

/**
 * Exposes the app's private [android.content.Context.getFilesDir] through Android's
 * Storage Access Framework (SAF) while Developer Mode is turned on.
 *
 * The provider is disabled by default in AndroidManifest.xml and toggled on/off by
 * [MainActivity] when Developer Mode changes.
 */
class ZeroDataDocumentsProvider : DocumentsProvider() {
    companion object {
        const val ROOT_ID = "zero_data"
        const val ROOT_DOC_ID = "root"

        private val DEFAULT_ROOT_PROJECTION = arrayOf(
            Root.COLUMN_ROOT_ID,
            Root.COLUMN_MIME_TYPES,
            Root.COLUMN_FLAGS,
            Root.COLUMN_ICON,
            Root.COLUMN_TITLE,
            Root.COLUMN_SUMMARY,
            Root.COLUMN_DOCUMENT_ID,
            Root.COLUMN_AVAILABLE_BYTES,
        )

        private val DEFAULT_DOCUMENT_PROJECTION = arrayOf(
            Document.COLUMN_DOCUMENT_ID,
            Document.COLUMN_MIME_TYPE,
            Document.COLUMN_DISPLAY_NAME,
            Document.COLUMN_LAST_MODIFIED,
            Document.COLUMN_FLAGS,
            Document.COLUMN_SIZE,
        )
    }

    override fun onCreate(): Boolean = true

    override fun queryRoots(projection: Array<out String>?): Cursor {
        val ctx = context ?: throw FileNotFoundException("Context unavailable")
        val root = baseDir()
        val result = MatrixCursor(projection ?: DEFAULT_ROOT_PROJECTION)
        result.newRow().apply {
            add(Root.COLUMN_ROOT_ID, ROOT_ID)
            add(Root.COLUMN_MIME_TYPES, "*/*")
            add(
                Root.COLUMN_FLAGS,
                Root.FLAG_SUPPORTS_CREATE or Root.FLAG_LOCAL_ONLY or Root.FLAG_SUPPORTS_IS_CHILD,
            )
            add(Root.COLUMN_ICON, ctx.applicationInfo.icon)
            add(Root.COLUMN_TITLE, rootTitle())
            add(Root.COLUMN_SUMMARY, ctx.packageName)
            add(Root.COLUMN_DOCUMENT_ID, ROOT_DOC_ID)
            add(Root.COLUMN_AVAILABLE_BYTES, root.usableSpace)
        }
        return result
    }

    override fun queryDocument(documentId: String, projection: Array<out String>?): Cursor {
        val file = resolveFile(documentId)
        if (!file.exists()) {
            throw FileNotFoundException("Missing document: $documentId")
        }
        val result = MatrixCursor(projection ?: DEFAULT_DOCUMENT_PROJECTION)
        includeFile(result, documentId, file)
        return result
    }

    override fun queryChildDocuments(
        parentDocumentId: String,
        projection: Array<out String>?,
        sortOrder: String?,
    ): Cursor {
        val parent = resolveFile(parentDocumentId)
        if (!parent.exists() || !parent.isDirectory) {
            throw FileNotFoundException("Directory not found: $parentDocumentId")
        }
        val base = baseDir()
        val result = MatrixCursor(projection ?: DEFAULT_DOCUMENT_PROJECTION)
        val children = parent.listFiles()
            ?.sortedWith(compareBy<File>({ !it.isDirectory }, { it.name.lowercase() }))
            .orEmpty()
        for (child in children) {
            val canonical = try {
                child.canonicalFile
            } catch (_: Exception) {
                continue
            }
            if (!isWithinBase(base, canonical)) continue
            includeFile(result, getDocIdForFile(canonical), canonical)
        }
        context?.contentResolver?.let { resolver ->
            result.setNotificationUri(
                resolver,
                DocumentsContract.buildChildDocumentsUri(authority(), parentDocumentId),
            )
        }
        return result
    }

    override fun getDocumentType(documentId: String): String {
        val file = resolveFile(documentId)
        if (!file.exists()) {
            throw FileNotFoundException("Missing document: $documentId")
        }
        return if (file.isDirectory) Document.MIME_TYPE_DIR else mimeTypeForFile(file)
    }

    override fun isChildDocument(parentDocumentId: String, documentId: String): Boolean {
        return try {
            val parent = resolveFile(parentDocumentId)
            val child = resolveFile(documentId)
            isWithinBase(parent, child)
        } catch (_: Exception) {
            false
        }
    }

    override fun openDocument(
        documentId: String,
        mode: String,
        signal: CancellationSignal?,
    ): ParcelFileDescriptor {
        val file = resolveFile(documentId)
        if (file.isDirectory) {
            throw FileNotFoundException("Cannot open directory: $documentId")
        }
        val accessMode = ParcelFileDescriptor.parseMode(mode)
        val isWrite = mode.contains('w')
        if (!isWrite && !file.exists()) {
            throw FileNotFoundException("Missing document: $documentId")
        }
        if (!isWrite) {
            return ParcelFileDescriptor.open(file, accessMode)
        }
        val parentDocId = file.parentFile?.let { parent ->
            try {
                getDocIdForFile(parent)
            } catch (_: Exception) {
                null
            }
        }
        return ParcelFileDescriptor.open(file, accessMode, Handler(Looper.getMainLooper())) {
            notifyChildrenChanged(parentDocId)
        }
    }

    override fun createDocument(
        parentDocumentId: String,
        mimeType: String,
        displayName: String,
    ): String {
        val parent = resolveFile(parentDocumentId)
        if (!parent.exists() || !parent.isDirectory) {
            throw FileNotFoundException("Parent directory not found: $parentDocumentId")
        }
        val cleanName = validateEntryName(displayName)
        val isDir = mimeType == Document.MIME_TYPE_DIR
        val target = resolveUniqueChild(parent, cleanName, isDir)
        if (!isWithinBase(baseDir(), target.canonicalFile)) {
            throw FileNotFoundException("Target escapes root directory: $displayName")
        }
        val created = if (isDir) target.mkdir() else target.createNewFile()
        if (!created) {
            throw FileNotFoundException("Failed to create document: $displayName")
        }
        notifyChildrenChanged(parentDocumentId)
        return getDocIdForFile(target)
    }

    override fun deleteDocument(documentId: String) {
        if (documentId == ROOT_DOC_ID) {
            throw FileNotFoundException("Cannot delete root directory")
        }
        val file = resolveFile(documentId)
        if (!file.exists()) {
            throw FileNotFoundException("Missing document: $documentId")
        }
        val parentDocId = file.parentFile?.let { getDocIdForFile(it) }
        val deleted = if (file.isDirectory) file.deleteRecursively() else file.delete()
        if (!deleted) {
            throw FileNotFoundException("Failed to delete document: $documentId")
        }
        notifyChildrenChanged(parentDocId)
    }

    override fun renameDocument(documentId: String, displayName: String): String {
        if (documentId == ROOT_DOC_ID) {
            throw FileNotFoundException("Cannot rename root directory")
        }
        val source = resolveFile(documentId)
        if (!source.exists()) {
            throw FileNotFoundException("Missing document: $documentId")
        }
        val cleanName = validateEntryName(displayName)
        val parent = source.parentFile ?: throw FileNotFoundException("Missing parent directory")
        val target = File(parent, cleanName)
        if (!isWithinBase(baseDir(), target.canonicalFile)) {
            throw FileNotFoundException("Target escapes root directory: $displayName")
        }
        if (target.exists()) {
            throw FileNotFoundException("Target already exists: $displayName")
        }
        if (!source.renameTo(target)) {
            throw FileNotFoundException("Failed to rename document: $documentId")
        }
        notifyChildrenChanged(getDocIdForFile(parent))
        return getDocIdForFile(target)
    }

    private fun baseDir(): File {
        val ctx = context ?: throw FileNotFoundException("Context unavailable")
        val dir = ctx.filesDir
        if (!dir.exists()) {
            dir.mkdirs()
        }
        return dir.canonicalFile
    }

    private fun authority(): String {
        val ctx = context ?: throw FileNotFoundException("Context unavailable")
        return "${ctx.packageName}.documents"
    }

    private fun rootTitle(): String {
        val ctx = context ?: return "零拍数据"
        val label = ctx.applicationInfo.loadLabel(ctx.packageManager).toString().trim()
        return when {
            label.isEmpty() || label == "零拍" -> "零拍数据"
            else -> "$label 数据"
        }
    }

    private fun resolveFile(documentId: String): File {
        val base = baseDir()
        if (documentId == ROOT_DOC_ID) return base
        if (documentId.isEmpty() || documentId.startsWith("/") || documentId.contains('\u0000')) {
            throw FileNotFoundException("Invalid document ID: $documentId")
        }
        val prefix = "$ROOT_DOC_ID/"
        if (!documentId.startsWith(prefix)) {
            throw FileNotFoundException("Unknown document ID: $documentId")
        }
        val rel = documentId.removePrefix(prefix)
        if (rel.isEmpty()) return base
        val segments = rel.split('/')
        if (segments.any { it.isEmpty() || it == "." || it == ".." || it.contains('\\') }) {
            throw FileNotFoundException("Path traversal rejected: $documentId")
        }
        val candidate = File(base, rel).canonicalFile
        if (!isWithinBase(base, candidate)) {
            throw FileNotFoundException("Document escapes root directory: $documentId")
        }
        return candidate
    }

    private fun getDocIdForFile(file: File): String {
        val base = baseDir()
        val canonical = file.canonicalFile
        if (!isWithinBase(base, canonical)) {
            throw FileNotFoundException("File outside root directory")
        }
        if (canonical == base) return ROOT_DOC_ID
        val rel = canonical.path
            .removePrefix("${base.path}${File.separator}")
            .replace(File.separatorChar, '/')
        return "$ROOT_DOC_ID/$rel"
    }

    private fun isWithinBase(base: File, target: File): Boolean {
        val basePath = base.path
        val targetPath = target.path
        return targetPath == basePath || targetPath.startsWith("$basePath${File.separator}")
    }

    private fun validateEntryName(displayName: String): String {
        val name = displayName.trim()
        if (
            name.isEmpty() ||
            name == "." ||
            name == ".." ||
            name.contains('/') ||
            name.contains('\\') ||
            name.contains('\u0000')
        ) {
            throw FileNotFoundException("Invalid display name: $displayName")
        }
        return name
    }

    private fun resolveUniqueChild(parent: File, name: String, isDir: Boolean): File {
        var candidate = File(parent, name)
        if (!candidate.exists()) return candidate
        val dot = if (!isDir) name.lastIndexOf('.') else -1
        val stem = if (dot > 0) name.substring(0, dot) else name
        val ext = if (dot > 0) name.substring(dot) else ""
        var index = 1
        while (candidate.exists()) {
            candidate = File(parent, "$stem ($index)$ext")
            index++
        }
        return candidate
    }

    private fun includeFile(result: MatrixCursor, docId: String, file: File) {
        val isRoot = docId == ROOT_DOC_ID
        val isDir = file.isDirectory
        val mimeType = if (isDir) Document.MIME_TYPE_DIR else mimeTypeForFile(file)
        var flags = 0
        if (isDir) {
            if (file.canWrite()) {
                flags = flags or Document.FLAG_DIR_SUPPORTS_CREATE
            }
            if (!isRoot && file.parentFile?.canWrite() == true) {
                flags = flags or Document.FLAG_SUPPORTS_DELETE or Document.FLAG_SUPPORTS_RENAME
            }
        } else {
            if (file.canWrite()) {
                flags = flags or Document.FLAG_SUPPORTS_WRITE
            }
            if (file.parentFile?.canWrite() == true) {
                flags = flags or Document.FLAG_SUPPORTS_DELETE or Document.FLAG_SUPPORTS_RENAME
            }
        }
        result.newRow().apply {
            add(Document.COLUMN_DOCUMENT_ID, docId)
            add(Document.COLUMN_DISPLAY_NAME, if (isRoot) rootTitle() else file.name)
            add(Document.COLUMN_SIZE, if (isDir) 0L else file.length())
            add(Document.COLUMN_MIME_TYPE, mimeType)
            add(Document.COLUMN_LAST_MODIFIED, file.lastModified())
            add(Document.COLUMN_FLAGS, flags)
        }
    }

    private fun mimeTypeForFile(file: File): String {
        val ext = file.extension.lowercase()
        if (ext.isEmpty()) return "application/octet-stream"
        return when (ext) {
            "db", "sqlite", "sqlite3" -> "application/x-sqlite3"
            "json" -> "application/json"
            "lrc", "log", "txt", "toml", "yaml", "yml" -> "text/plain"
            else -> MimeTypeMap.getSingleton().getMimeTypeFromExtension(ext)
                ?: "application/octet-stream"
        }
    }

    private fun notifyChildrenChanged(parentDocId: String?) {
        if (parentDocId.isNullOrEmpty()) return
        val ctx = context ?: return
        ctx.contentResolver.notifyChange(
            DocumentsContract.buildChildDocumentsUri(authority(), parentDocId),
            null,
        )
    }
}
