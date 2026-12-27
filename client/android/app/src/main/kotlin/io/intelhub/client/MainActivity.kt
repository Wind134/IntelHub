package io.intelhub.client

import android.content.Intent
import android.graphics.Color
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.provider.Settings
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyPermanentlyInvalidatedException
import android.security.keystore.KeyProperties
import android.util.Base64
import android.view.Display
import android.view.Surface
import android.view.SurfaceHolder
import android.view.SurfaceView
import android.view.View
import android.view.ViewGroup
import android.view.WindowManager
import androidx.core.content.ContextCompat
import androidx.core.content.FileProvider
import androidx.core.view.WindowCompat
import io.flutter.embedding.android.FlutterActivity
import io.flutter.embedding.engine.FlutterEngine
import io.flutter.plugin.common.MethodChannel
import java.io.File
import java.security.KeyStore
import java.security.UnrecoverableKeyException
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

class MainActivity : FlutterActivity() {
    private val channelName = "io.intelhub.client/native"
    private val secureChannelName = "io.intelhub.client/secure"
    private val keyAlias = "informationhub_local_vault_key_v1"
    private var currentRefreshRate: Float = 60.0f
    private var lastVotedFrameRate: Float = -1f
    private var highRefreshEnabled: Boolean = true
    private var hookedSurfaceView: SurfaceView? = null

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableImmersiveEdgeToEdge()
        applyHighRefreshRate(true)
    }

    override fun onResume() {
        super.onResume()
        applyHighRefreshRate(highRefreshEnabled)
    }

    override fun onFlutterUiDisplayed() {
        super.onFlutterUiDisplayed()
        applyHighRefreshRate(highRefreshEnabled)
    }

    private fun findSurfaceView(view: View?): SurfaceView? {
        if (view == null) return null
        if (view is SurfaceView) return view
        if (view is ViewGroup) {
            for (i in 0 until view.childCount) {
                val found = findSurfaceView(view.getChildAt(i))
                if (found != null) return found
            }
        }
        return null
    }

    private fun applySurfaceFrameRate(surface: Surface?, targetHz: Float) {
        if (surface == null || !surface.isValid) return
        if (lastVotedFrameRate == targetHz) return
        lastVotedFrameRate = targetHz
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
            surface.setFrameRate(
                targetHz,
                Surface.FRAME_RATE_COMPATIBILITY_DEFAULT,
                Surface.CHANGE_FRAME_RATE_ONLY_IF_SEAMLESS
            )
        } else if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            surface.setFrameRate(targetHz, Surface.FRAME_RATE_COMPATIBILITY_DEFAULT)
        }
    }

    private fun ensureSurfaceFrameRateVote(targetHz: Float) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.R) return
        val sv = hookedSurfaceView ?: findSurfaceView(window?.decorView) ?: return
        if (hookedSurfaceView !== sv) {
            hookedSurfaceView = sv
            sv.holder.addCallback(object : SurfaceHolder.Callback {
                override fun surfaceCreated(holder: SurfaceHolder) {
                    lastVotedFrameRate = -1f
                    applySurfaceFrameRate(holder.surface, if (highRefreshEnabled) currentRefreshRate else 0f)
                }

                override fun surfaceChanged(holder: SurfaceHolder, format: Int, width: Int, height: Int) {
                    applySurfaceFrameRate(holder.surface, if (highRefreshEnabled) currentRefreshRate else 0f)
                }

                override fun surfaceDestroyed(holder: SurfaceHolder) {}
            })
        }
        applySurfaceFrameRate(sv.holder.surface, targetHz)
    }

    private fun enableImmersiveEdgeToEdge() {
        WindowCompat.setDecorFitsSystemWindows(window, false)
        @Suppress("DEPRECATION")
        run {
            window.statusBarColor = Color.TRANSPARENT
            window.navigationBarColor = Color.TRANSPARENT
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
            val lp = window.attributes
            lp.layoutInDisplayCutoutMode =
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                    WindowManager.LayoutParams.LAYOUT_IN_DISPLAY_CUTOUT_MODE_ALWAYS
                } else {
                    WindowManager.LayoutParams.LAYOUT_IN_DISPLAY_CUTOUT_MODE_SHORT_EDGES
                }
            window.attributes = lp
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            window.isStatusBarContrastEnforced = false
            window.isNavigationBarContrastEnforced = false
        }
    }

    private fun generateKeystoreKey(): SecretKey {
        val gen = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, "AndroidKeyStore")
        val spec = KeyGenParameterSpec.Builder(
            keyAlias,
            KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT
        )
            .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
            .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
            .setKeySize(256)
            .build()
        gen.init(spec)
        return gen.generateKey()
    }

    private fun resetKeystoreKey(): SecretKey {
        val ks = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }
        if (ks.containsAlias(keyAlias)) {
            ks.deleteEntry(keyAlias)
        }
        return generateKeystoreKey()
    }

    private fun getOrCreateKeystoreKey(): SecretKey {
        val ks = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }
        return try {
            val existing = ks.getEntry(keyAlias, null) as? KeyStore.SecretKeyEntry
            existing?.secretKey ?: generateKeystoreKey()
        } catch (_: KeyPermanentlyInvalidatedException) {
            if (ks.containsAlias(keyAlias)) {
                ks.deleteEntry(keyAlias)
            }
            generateKeystoreKey()
        } catch (_: UnrecoverableKeyException) {
            if (ks.containsAlias(keyAlias)) {
                ks.deleteEntry(keyAlias)
            }
            generateKeystoreKey()
        }
    }

    private fun keystoreEncrypt(plain: String): String {
        val cipher = Cipher.getInstance("AES/GCM/NoPadding")
        try {
            cipher.init(Cipher.ENCRYPT_MODE, getOrCreateKeystoreKey())
        } catch (_: KeyPermanentlyInvalidatedException) {
            cipher.init(Cipher.ENCRYPT_MODE, resetKeystoreKey())
        } catch (_: UnrecoverableKeyException) {
            cipher.init(Cipher.ENCRYPT_MODE, resetKeystoreKey())
        }
        val iv = cipher.iv
        val enc = cipher.doFinal(plain.toByteArray(Charsets.UTF_8))
        return Base64.encodeToString(iv, Base64.NO_WRAP) + ":" + Base64.encodeToString(enc, Base64.NO_WRAP)
    }

    private fun keystoreDecrypt(packed: String): String {
        val parts = packed.split(":")
        if (parts.size != 2) throw IllegalArgumentException("invalid cipher blob")
        val iv = Base64.decode(parts[0], Base64.NO_WRAP)
        val enc = Base64.decode(parts[1], Base64.NO_WRAP)
        val cipher = Cipher.getInstance("AES/GCM/NoPadding")
        cipher.init(Cipher.DECRYPT_MODE, getOrCreateKeystoreKey(), GCMParameterSpec(128, iv))
        val plain = cipher.doFinal(enc)
        return String(plain, Charsets.UTF_8)
    }

    private fun applyHighRefreshRate(enabled: Boolean): Double {
        highRefreshEnabled = enabled
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.M) {
            return 60.0
        }
        try {
            val activeDisplay: Display? = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                display
            } else {
                @Suppress("DEPRECATION")
                windowManager.defaultDisplay
            }
            if (activeDisplay == null) return currentRefreshRate.toDouble()

            val currentMode = activeDisplay.mode
            val lp = window.attributes
            if (!enabled) {
                lp.preferredDisplayModeId = 0
                lp.preferredRefreshRate = 0f
                window.attributes = lp
                currentRefreshRate = 60.0f
                ensureSurfaceFrameRateVote(0f)
                return 60.0
            }

            val bestMode = activeDisplay.supportedModes
                .filter {
                    it.physicalWidth == currentMode.physicalWidth &&
                        it.physicalHeight == currentMode.physicalHeight
                }
                .maxByOrNull { it.refreshRate }
                ?: activeDisplay.supportedModes.maxByOrNull { it.refreshRate }

            if (bestMode != null) {
                lp.preferredDisplayModeId = bestMode.modeId
                lp.preferredRefreshRate = bestMode.refreshRate
                window.attributes = lp
                currentRefreshRate = bestMode.refreshRate
                ensureSurfaceFrameRateVote(bestMode.refreshRate)
                return bestMode.refreshRate.toDouble()
            }
        } catch (_: Exception) {
        }
        return currentRefreshRate.toDouble()
    }

    override fun configureFlutterEngine(flutterEngine: FlutterEngine) {
        super.configureFlutterEngine(flutterEngine)

        MethodChannel(flutterEngine.dartExecutor.binaryMessenger, secureChannelName)
            .setMethodCallHandler { call, result ->
                try {
                    when (call.method) {
                        "encrypt" -> {
                            val plain = call.argument<String>("plain") ?: ""
                            result.success(keystoreEncrypt(plain))
                        }
                        "decrypt" -> {
                            val cipher = call.argument<String>("cipher") ?: ""
                            result.success(keystoreDecrypt(cipher))
                        }
                        else -> result.notImplemented()
                    }
                } catch (e: Exception) {
                    result.error("KEYSTORE_ERROR", e.message, null)
                }
            }

        MethodChannel(flutterEngine.dartExecutor.binaryMessenger, channelName)
            .setMethodCallHandler { call, result ->
                try {
                    when (call.method) {
                        "setHighRefreshRate" -> {
                            val enabled = call.argument<Boolean>("enabled") ?: true
                            val hz = applyHighRefreshRate(enabled)
                            result.success(hz)
                        }
                        "startKeepAlive" -> {
                            val text = call.argument<String>("text") ?: "正在实时监测突发情报"
                            val intent = Intent(this, IntelKeepAliveService::class.java).apply {
                                action = IntelKeepAliveService.ACTION_START
                                putExtra(IntelKeepAliveService.EXTRA_TEXT, text)
                            }
                            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                                ContextCompat.startForegroundService(this, intent)
                            } else {
                                startService(intent)
                            }
                            result.success(true)
                        }
                        "stopKeepAlive" -> {
                            val intent = Intent(this, IntelKeepAliveService::class.java)
                            stopService(intent)
                            result.success(true)
                        }
                        "openNotificationSettings" -> {
                            val intent = Intent().apply {
                                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                                    action = Settings.ACTION_APP_NOTIFICATION_SETTINGS
                                    putExtra(Settings.EXTRA_APP_PACKAGE, packageName)
                                } else {
                                    action = Settings.ACTION_APPLICATION_DETAILS_SETTINGS
                                    data = Uri.fromParts("package", packageName, null)
                                }
                                addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                            }
                            startActivity(intent)
                            result.success(true)
                        }
                        "openBatterySettings" -> {
                            try {
                                val intent = Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS).apply {
                                    data = Uri.parse("package:$packageName")
                                    addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                                }
                                startActivity(intent)
                            } catch (_: Exception) {
                                val fallback = Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS).apply {
                                    addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                                }
                                startActivity(fallback)
                            }
                            result.success(true)
                        }
                        "getOtaCacheDir" -> {
                            val dir = File(cacheDir, "ota").apply { if (!exists()) mkdirs() }
                            result.success(dir.absolutePath)
                        }
                        "installApk" -> {
                            val path = call.argument<String>("path") ?: ""
                            val otaDir = File(cacheDir, "ota").canonicalFile
                            val apkFile = File(path).canonicalFile
                            val isAllowedApk = apkFile.parentFile == otaDir &&
                                apkFile.name.lowercase().endsWith(".apk")
                            if (!isAllowedApk) {
                                result.error("INVALID_APK_PATH", "仅允许安装应用私有更新目录中的 APK 文件", null)
                            } else if (!apkFile.exists() || !apkFile.isFile) {
                                result.error("APK_NOT_FOUND", "安装包文件不存在", null)
                            } else if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O && !packageManager.canRequestPackageInstalls()) {
                                val permIntent = Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES).apply {
                                    data = Uri.parse("package:$packageName")
                                    addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                                }
                                startActivity(permIntent)
                                result.success("need_permission")
                            } else {
                                val apkUri = FileProvider.getUriForFile(this, "$packageName.fileprovider", apkFile)
                                val installIntent = Intent(Intent.ACTION_VIEW).apply {
                                    setDataAndType(apkUri, "application/vnd.android.package-archive")
                                    addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
                                    addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                                }
                                startActivity(installIntent)
                                result.success("launched")
                            }
                        }
                        else -> result.notImplemented()
                    }
                } catch (e: Exception) {
                    result.error("NATIVE_ERROR", e.message, null)
                }
            }
    }
}
