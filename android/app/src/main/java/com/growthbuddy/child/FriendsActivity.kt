package com.growthbuddy.child

import android.Manifest
import android.content.Intent
import android.content.res.Configuration
import android.os.Bundle
import androidx.activity.result.contract.ActivityResultContracts
import androidx.appcompat.app.AppCompatActivity
import com.growthbuddy.child.databinding.ActivityFriendsBinding

/**
 * 兼容跳转入口：复用 [ChildMessagesTabController]（无顶部返回栏）。
 */
class FriendsActivity : AppCompatActivity() {

    companion object {
        const val EXTRA_INITIAL_MODE = "initial_mode"
    }

    private lateinit var binding: ActivityFriendsBinding
    private lateinit var api: ApiClient
    private lateinit var sound: NativeSoundEngine
    private lateinit var controller: ChildMessagesTabController
    private var hasChangedState = false

    private val audioPermLauncher = registerForActivityResult(
        ActivityResultContracts.RequestPermission()
    ) { granted ->
        controller.onAudioPermissionResult(granted)
    }

    private val cameraPermLauncher = registerForActivityResult(
        ActivityResultContracts.RequestPermission()
    ) { granted ->
        controller.onCameraPermissionResult(granted)
    }

    private val galleryImgLauncher = registerForActivityResult(
        ActivityResultContracts.GetContent()
    ) { uri ->
        controller.onImagePicked(uri)
    }

    private val cameraPhotoLauncher = registerForActivityResult(
        ActivityResultContracts.TakePicture()
    ) { ok ->
        controller.onCameraCaptured(ok)
    }

    private val qrScanLauncher = registerForActivityResult(
        ActivityResultContracts.StartActivityForResult()
    ) { res ->
        if (res.resultCode == RESULT_OK) {
            val raw = res.data?.getStringExtra(QrScanActivity.EXTRA_QR_RESULT).orEmpty()
            controller.onQrScanResult(raw)
        }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        binding = ActivityFriendsBinding.inflate(layoutInflater)
        setContentView(binding.root)

        api = ApiClient(this)
        sound = NativeSoundEngine(this)

        controller = ChildMessagesTabController(
            activity = this,
            binding = binding.messagesPane,
            api = api,
            sound = sound,
            onRequestAudioPermission = { audioPermLauncher.launch(Manifest.permission.RECORD_AUDIO) },
            onRequestCameraPermission = { cameraPermLauncher.launch(Manifest.permission.CAMERA) },
            onLaunchGallery = { galleryImgLauncher.launch("image/*") },
            onLaunchCamera = { uri -> cameraPhotoLauncher.launch(uri) },
            onLaunchQrScan = { qrScanLauncher.launch(Intent(this, QrScanActivity::class.java)) },
            onStateDirty = {
                hasChangedState = true
                setResult(RESULT_OK)
            }
        )

        onBackPressedDispatcher.addCallback(this, object : androidx.activity.OnBackPressedCallback(true) {
            override fun handleOnBackPressed() {
                if (!controller.handleBackPressed()) {
                    if (hasChangedState) setResult(RESULT_OK)
                    finish()
                }
            }
        })

        val initial = intent.getStringExtra(EXTRA_INITIAL_MODE) ?: "chat"
        controller.openInitialMode(initial)
    }

    override fun onResume() {
        super.onResume()
        controller.setTabActive(true)
    }

    override fun onPause() {
        controller.setTabActive(false)
        super.onPause()
    }

    override fun onConfigurationChanged(newConfig: Configuration) {
        super.onConfigurationChanged(newConfig)
        controller.onConfigurationChanged()
    }

    override fun onDestroy() {
        controller.onDestroy()
        sound.release()
        api.shutdown()
        super.onDestroy()
    }
}
