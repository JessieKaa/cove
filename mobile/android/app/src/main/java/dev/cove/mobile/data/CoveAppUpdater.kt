package dev.cove.mobile.data

import android.content.Context
import android.content.Intent
import android.content.pm.PackageInfo
import android.content.pm.PackageManager
import android.content.pm.Signature
import android.net.Uri
import android.os.Build
import android.provider.Settings
import androidx.core.content.FileProvider
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.Response
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.FileOutputStream
import java.security.MessageDigest
import java.util.concurrent.TimeUnit

data class AppReleaseInfo(
    val tag: String,
    val version: String,
    val assetName: String,
    val apkDownloadUrl: String,
    val apkSizeBytes: Long,
    val checksumsUrl: String?,
    val releaseNotes: String,
    val htmlUrl: String
)

sealed class AppUpdateState {
    data object Idle : AppUpdateState()
    data object Checking : AppUpdateState()
    data class UpToDate(val currentVersion: String) : AppUpdateState()
    data class Available(val release: AppReleaseInfo) : AppUpdateState()
    data class Downloading(val release: AppReleaseInfo, val progress: Float) : AppUpdateState()
    data class ReadyToInstall(val release: AppReleaseInfo, val apkFile: File) : AppUpdateState()
    data class Error(val message: String) : AppUpdateState()
}

/**
 * SemVer 2.0.0 comparator supporting desktop tags (`v0.2.3`) as well as
 * standalone mobile release tags (`mobile-v0.2.3`, `android-v0.2.3`) and prereleases.
 */
object CoveSemVer {
    data class Parsed(
        val major: Int,
        val minor: Int,
        val patch: Int,
        val prerelease: List<String>
    ) : Comparable<Parsed> {
        override fun compareTo(other: Parsed): Int {
            if (major != other.major) return major.compareTo(other.major)
            if (minor != other.minor) return minor.compareTo(other.minor)
            if (patch != other.patch) return patch.compareTo(other.patch)
            if (prerelease.isEmpty() && other.prerelease.isEmpty()) return 0
            if (prerelease.isEmpty()) return 1 // final > prerelease
            if (other.prerelease.isEmpty()) return -1
            val len = minOf(prerelease.size, other.prerelease.size)
            for (i in 0 until len) {
                val a = prerelease[i]
                val b = other.prerelease[i]
                val ai = a.toIntOrNull()
                val bi = b.toIntOrNull()
                val cmp = when {
                    ai != null && bi != null -> ai.compareTo(bi)
                    ai != null -> -1
                    bi != null -> 1
                    else -> a.compareTo(b)
                }
                if (cmp != 0) return cmp
            }
            return prerelease.size.compareTo(other.prerelease.size)
        }
    }

    fun normalize(raw: String): String {
        var s = raw.trim()
        for (prefix in listOf("android-", "ios-", "mobile-")) {
            if (s.startsWith(prefix, ignoreCase = true)) {
                s = s.drop(prefix.length)
            }
        }
        if (s.startsWith("v", ignoreCase = true)) s = s.drop(1)
        return s.substringBefore('+')
    }

    fun parse(raw: String): Parsed? {
        val norm = normalize(raw)
        if (norm.isEmpty()) return null
        val dashIdx = norm.indexOf('-')
        val core = if (dashIdx >= 0) norm.substring(0, dashIdx) else norm
        val pre = if (dashIdx >= 0) norm.substring(dashIdx + 1).split('.').filter { it.isNotEmpty() } else emptyList()
        val parts = core.split('.')
        if (parts.size != 3) return null
        val maj = parts[0].toIntOrNull() ?: return null
        val min = parts[1].toIntOrNull() ?: return null
        val pat = parts[2].toIntOrNull() ?: return null
        return Parsed(maj, min, pat, pre)
    }

    fun isNewer(candidate: String, current: String): Boolean {
        val c = parse(candidate) ?: return false
        val cur = parse(current) ?: return false
        return c > cur
    }
}

/**
 * GitHub Releases updater for Cove Android.
 * Queries `/releases?per_page=100` (not `/releases/latest`) and paginates past
 * desktop-only (`v*.*.*`) releases so standalone Android releases (`android-v*.*.*` /
 * `mobile-v*.*.*`) remain discoverable even when desktop ships frequently.
 */
class CoveAppUpdater(
    private val repoSlug: String = "murongg/cove",
    private val apiBaseUrl: String = "https://api.github.com",
    // Keep default system proxy here so GitHub remains reachable when the user routes internet via proxy.
    private val httpClient: OkHttpClient = OkHttpClient.Builder()
        .connectTimeout(15, TimeUnit.SECONDS)
        .readTimeout(60, TimeUnit.SECONDS)
        .followRedirects(true)
        .build(),
    private val perPage: Int = 100,
    private val maxPages: Int = 5,
    private val maxApkBytes: Long = 512L * 1024 * 1024,
    private val maxChecksumBytes: Long = 256 * 1024
) {
    private val json = Json { ignoreUnknownKeys = true }
    private val safeClient: OkHttpClient = httpClient.newBuilder()
        .followRedirects(false)
        .followSslRedirects(false)
        .build()

    suspend fun checkForUpdate(currentVersion: String): AppReleaseInfo? = withContext(Dispatchers.IO) {
        var best: Pair<CoveSemVer.Parsed, AppReleaseInfo>? = null
        var sawStableApkRelease = false

        for (page in 1..maxPages) {
            val url = "${apiBaseUrl.trimEnd('/')}/repos/$repoSlug/releases?per_page=$perPage&page=$page"
            validateUrl(url, "release API")
            val req = Request.Builder()
                .url(url)
                .header("Accept", "application/vnd.github+json")
                .header("User-Agent", "CoveAndroid/$currentVersion")
                .get()
                .build()

            val body = httpClient.newCall(req).execute().use { resp ->
                val text = resp.body?.string().orEmpty()
                if (resp.code !in 200..299) {
                    throw IllegalStateException("GitHub API HTTP ${resp.code}")
                }
                text
            }

            val releases = json.decodeFromString<List<GhReleaseDTO>>(body)
            for (rel in releases) {
                if (rel.draft || rel.prerelease) continue
                val apkAsset = rel.assets.firstOrNull {
                    it.name.endsWith("-android.apk", ignoreCase = true) || it.name.endsWith(".apk", ignoreCase = true)
                } ?: continue
                sawStableApkRelease = true
                val parsedVer = CoveSemVer.parse(rel.tagName) ?: continue
                if (!CoveSemVer.isNewer(rel.tagName, currentVersion)) continue

                val checksumAssets = rel.assets.filter { it.name.equals("SHA256SUMS.txt", ignoreCase = true) }
                if (checksumAssets.size != 1) continue
                val checksumAsset = checksumAssets.single()
                if (!isAllowedUrl(apkAsset.browserDownloadUrl) || !isAllowedUrl(checksumAsset.browserDownloadUrl)) continue
                if (!isSafeAssetName(apkAsset.name) || !isSafeAssetName(checksumAsset.name)) continue
                val info = AppReleaseInfo(
                    tag = rel.tagName,
                    version = CoveSemVer.normalize(rel.tagName),
                    assetName = apkAsset.name,
                    apkDownloadUrl = apkAsset.browserDownloadUrl,
                    apkSizeBytes = apkAsset.size,
                    checksumsUrl = checksumAsset.browserDownloadUrl,
                    releaseNotes = rel.body.orEmpty().trim(),
                    htmlUrl = rel.htmlUrl
                )
                if (best == null || parsedVer > best.first) {
                    best = parsedVer to info
                }
            }
            // GitHub returns releases newest-first; once we've seen a stable APK
            // release (or hit the last page), older pages won't hold a newer build.
            if (sawStableApkRelease || releases.size < perPage) {
                break
            }
        }
        best?.second
    }

    suspend fun downloadAndVerify(
        release: AppReleaseInfo,
        updatesDir: File,
        onProgress: (Float) -> Unit
    ): File = withContext(Dispatchers.IO) {
        if (!isSafeAssetName(release.assetName)) {
            throw SecurityException("Invalid APK asset name")
        }
        if (!isAllowedUrl(release.apkDownloadUrl)) {
            throw SecurityException("APK download URL must use HTTPS")
        }
        val checksumUrl = release.checksumsUrl?.takeIf { it.isNotBlank() }
            ?: throw SecurityException("Missing SHA256SUMS.txt asset")
        if (!isAllowedUrl(checksumUrl)) {
            throw SecurityException("Checksum URL must use HTTPS")
        }
        val expectedHash = fetchExpectedSha256(checksumUrl, release.assetName)

        updatesDir.mkdirs()
        val targetFile = File(updatesDir, release.assetName)
        val tmpFile = File.createTempFile("cove-update-", ".part", updatesDir)
        try {
            val req = Request.Builder()
                .url(release.apkDownloadUrl)
                .header("User-Agent", "CoveAndroid")
                .get()
                .build()

            val actualHash = executeFollowingRedirects(req, "APK download").use { resp ->
                if (resp.code !in 200..299) {
                    throw IllegalStateException("APK download failed (HTTP ${resp.code})")
                }
                val body = resp.body ?: throw IllegalStateException("Empty APK response body")
                val total = if (body.contentLength() > 0) body.contentLength() else release.apkSizeBytes
                if (total > maxApkBytes) {
                    throw SecurityException("APK exceeds size limit")
                }
                val digest = MessageDigest.getInstance("SHA-256")
                var downloaded = 0L

                body.byteStream().use { input ->
                    FileOutputStream(tmpFile).use { output ->
                        val buf = ByteArray(16 * 1024)
                        while (true) {
                            val n = input.read(buf)
                            if (n < 0) break
                            downloaded += n
                            if (downloaded > maxApkBytes) {
                                throw SecurityException("APK exceeds size limit")
                            }
                            output.write(buf, 0, n)
                            digest.update(buf, 0, n)
                            if (total > 0) {
                                onProgress((downloaded.toFloat() / total.toFloat()).coerceIn(0f, 1f))
                            }
                        }
                    }
                }
                digest.digest().joinToString("") { "%02x".format(it) }
            }

            if (!expectedHash.equals(actualHash, ignoreCase = true)) {
                throw SecurityException("SHA-256 verification failed for ${release.assetName}")
            }
            if (targetFile.exists()) targetFile.delete()
            if (!tmpFile.renameTo(targetFile)) {
                tmpFile.copyTo(targetFile, overwrite = true)
            }
            onProgress(1f)
            targetFile
        } catch (e: Throwable) {
            if (tmpFile.exists()) tmpFile.delete()
            throw e
        } finally {
            if (tmpFile.exists() && tmpFile != targetFile) tmpFile.delete()
        }
    }

    private fun fetchExpectedSha256(url: String, assetName: String): String {
        if (!isAllowedUrl(url)) {
            throw SecurityException("Checksum URL must use HTTPS")
        }
        val req = Request.Builder().url(url).header("User-Agent", "CoveAndroid").get().build()
        val text = executeFollowingRedirects(req, "checksum download").use { resp ->
            if (resp.code !in 200..299) {
                throw IllegalStateException("Checksum download failed (HTTP ${resp.code})")
            }
            val body = resp.body ?: throw IllegalStateException("Empty checksum response body")
            if (body.contentLength() > maxChecksumBytes) {
                throw SecurityException("Checksum response exceeds size limit")
            }
            val out = ByteArrayOutputStream()
            body.byteStream().use { input ->
                val buf = ByteArray(4096)
                var total = 0L
                while (true) {
                    val n = input.read(buf)
                    if (n < 0) break
                    total += n
                    if (total > maxChecksumBytes) throw SecurityException("Checksum response exceeds size limit")
                    out.write(buf, 0, n)
                }
            }
            out.toString(Charsets.UTF_8.name())
        }
        return parseSha256Sums(text, assetName)
            ?: throw SecurityException("Checksum entry missing or ambiguous for $assetName")
    }

    private fun executeFollowingRedirects(initial: Request, label: String): Response {
        var current = initial
        var redirects = 0
        while (true) {
            val resp = safeClient.newCall(current).execute()
            if (!resp.isRedirect) return resp
            val location = resp.header("Location")
            resp.close()
            if (location.isNullOrBlank() || redirects >= 5) {
                throw SecurityException("Invalid redirect for $label")
            }
            val next = current.url.resolve(location) ?: throw SecurityException("Invalid redirect URL for $label")
            if (!isAllowedUrl(next.toString())) {
                throw SecurityException("Redirect URL must use HTTPS for $label")
            }
            current = current.newBuilder().url(next).build()
            redirects++
        }
    }

    private fun validateUrl(raw: String, label: String) {
        if (!isAllowedUrl(raw)) {
            throw SecurityException("$label URL must use HTTPS")
        }
    }

    private fun isAllowedUrl(raw: String): Boolean {
        val url = raw.toHttpUrlOrNull() ?: return false
        if (url.scheme == "https") return true
        if (url.scheme != "http") return false
        // Allow loopback HTTP only for local synthetic tests (apiBaseUrl itself
        // must be loopback); production release URLs require HTTPS.
        val base = apiBaseUrl.toHttpUrlOrNull() ?: return false
        val baseLoopback = base.host == "localhost" || base.host == "127.0.0.1" || base.host == "::1"
        val targetLoopback = url.host == "localhost" || url.host == "127.0.0.1" || url.host == "::1"
        return baseLoopback && targetLoopback
    }

    private fun isSafeAssetName(name: String): Boolean {
        return name.isNotBlank() && name == File(name).name &&
            !name.contains('/') && !name.contains('\\') && name != "." && name != ".."
    }

    companion object {
        fun parseSha256Sums(content: String, assetName: String): String? {
            var matched: String? = null
            for (line in content.lineSequence()) {
                val trimmed = line.trim()
                if (trimmed.isEmpty() || trimmed.startsWith("#")) continue
                val parts = trimmed.split(Regex("\\s+"), limit = 2)
                if (parts.size != 2) continue
                val hash = parts[0].trim()
                val rawName = parts[1].trim().removePrefix("*")
                if (rawName.contains('/') || rawName.contains('\\') || rawName.contains("..")) return null
                if (rawName == assetName && Regex("^[0-9a-fA-F]{64}$").matches(hash)) {
                    if (matched != null) return null // duplicate or ambiguous entry
                    matched = hash.lowercase()
                }
            }
            return matched
        }

        private fun certDigests(signatures: Array<Signature>?): Set<String> {
            if (signatures == null) return emptySet()
            return signatures.map { sig ->
                MessageDigest.getInstance("SHA-256").digest(sig.toByteArray())
                    .joinToString("") { "%02x".format(it) }
            }.toSet()
        }

        @Suppress("DEPRECATION")
        private fun packageSigningDigests(pm: PackageManager, info: PackageInfo?): Set<String> {
            if (info == null) return emptySet()
            return if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
                val signing = info.signingInfo ?: return emptySet()
                if (signing.hasMultipleSigners()) {
                    certDigests(signing.apkContentsSigners)
                } else {
                    certDigests(signing.signingCertificateHistory)
                }
            } else {
                certDigests(info.signatures)
            }
        }

        /**
         * Verifies that a downloaded APK is signed by the same certificate(s) as
         * the currently installed Cove app. Callers must treat a mismatch as fatal.
         */
        @Suppress("DEPRECATION")
        fun verifyApkSignature(context: Context, apkFile: File) {
            val pm = context.packageManager
            val flags = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
                PackageManager.GET_SIGNING_CERTIFICATES
            } else {
                PackageManager.GET_SIGNATURES
            }
            val archive = pm.getPackageArchiveInfo(apkFile.absolutePath, flags)
            val current = try {
                pm.getPackageInfo(context.packageName, flags)
            } catch (e: PackageManager.NameNotFoundException) {
                throw SecurityException("Cannot read installed package signature", e)
            }
            val archiveDigests = packageSigningDigests(pm, archive)
            val currentDigests = packageSigningDigests(pm, current)
            if (archiveDigests.isEmpty() || currentDigests.isEmpty() || archiveDigests != currentDigests) {
                throw SecurityException("APK signing certificate does not match installed app")
            }
        }

        /**
         * Launches Android's native package installer for a verified APK, or opens
         * the per-app "Install unknown apps" permission screen when first needed.
         * Returns true if the installer was launched, false if user permission is required first.
         */
        fun launchApkInstaller(context: Context, apkFile: File): Boolean {
            verifyApkSignature(context, apkFile)
            if (!context.packageManager.canRequestPackageInstalls()) {
                val permIntent = Intent(
                    Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES,
                    Uri.parse("package:${context.packageName}")
                ).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                context.startActivity(permIntent)
                return false
            }
            val uri = FileProvider.getUriForFile(
                context,
                "${context.packageName}.fileprovider",
                apkFile
            )
            val installIntent = Intent(Intent.ACTION_VIEW).apply {
                setDataAndType(uri, "application/vnd.android.package-archive")
                addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
                addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            }
            context.startActivity(installIntent)
            return true
        }
    }
}

@Serializable
private data class GhReleaseDTO(
    @SerialName("tag_name") val tagName: String = "",
    val draft: Boolean = false,
    val prerelease: Boolean = false,
    val body: String? = null,
    @SerialName("html_url") val htmlUrl: String = "",
    val assets: List<GhAssetDTO> = emptyList()
)

@Serializable
private data class GhAssetDTO(
    val name: String = "",
    val size: Long = 0L,
    @SerialName("browser_download_url") val browserDownloadUrl: String = ""
)
