import java.io.FileInputStream
import java.util.Properties

plugins {
    id("com.android.application")
    id("kotlin-android")
    // The Flutter Gradle Plugin must be applied after the Android and Kotlin Gradle plugins.
    id("dev.flutter.flutter-gradle-plugin")
}

val keystoreProperties = Properties()
val keystorePropertiesFile = rootProject.file("key.properties")
if (keystorePropertiesFile.exists()) {
    FileInputStream(keystorePropertiesFile).use { keystoreProperties.load(it) }
}

fun signingProp(envKey: String, propKey: String): String? {
    val fromEnv = System.getenv(envKey)?.trim()
    if (!fromEnv.isNullOrEmpty()) return fromEnv
    val fromProp = keystoreProperties.getProperty(propKey)?.trim()
    return if (fromProp.isNullOrEmpty()) null else fromProp
}

val releaseKeystorePath = signingProp("ANDROID_KEYSTORE_PATH", "storeFile")
val releaseStorePassword = signingProp("ANDROID_KEYSTORE_PASSWORD", "storePassword")
val releaseKeyAlias = signingProp("ANDROID_KEY_ALIAS", "keyAlias")
val releaseKeyPassword = signingProp("ANDROID_KEY_PASSWORD", "keyPassword")
val hasReleaseSigning = !releaseKeystorePath.isNullOrEmpty() &&
    !releaseStorePassword.isNullOrEmpty() &&
    !releaseKeyAlias.isNullOrEmpty() &&
    !releaseKeyPassword.isNullOrEmpty()

val debugAbiEnv = System.getenv("ZERO_ANDROID_DEBUG_ABI")?.trim()?.ifEmpty { null }
if (debugAbiEnv != null && debugAbiEnv !in setOf("arm64-v8a", "x86_64")) {
    throw GradleException("Unsupported ZERO_ANDROID_DEBUG_ABI: $debugAbiEnv")
}

android {
    namespace = "dev.sheyiyuan.zero_beat_gui"
    compileSdk = flutter.compileSdkVersion
    ndkVersion = flutter.ndkVersion

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    defaultConfig {
        // TODO: Specify your own unique Application ID (https://developer.android.com/studio/build/application-id.html).
        applicationId = "dev.sheyiyuan.zero_beat_gui"
        // You can update the following values to match your application needs.
        // For more information, see: https://flutter.dev/to/review-gradle-config.
        minSdk = 24
        // Flutter's target-platform flag does not filter JNI libraries contributed
        // by plugins. Keep arm64 as the default for all variants.
        ndk {
            abiFilters.clear()
            abiFilters.add("arm64-v8a")
        }
        targetSdk = flutter.targetSdkVersion
        versionCode = flutter.versionCode
        versionName = flutter.versionName
        manifestPlaceholders["appLabel"] = "零拍"
    }

    signingConfigs {
        if (hasReleaseSigning) {
            create("release") {
                storeFile = rootProject.file(releaseKeystorePath!!)
                storePassword = releaseStorePassword
                keyAlias = releaseKeyAlias
                keyPassword = releaseKeyPassword
            }
        }
    }

    lint {
        // AGP 9.x 的 lintVitalAnalyzeRelease 在第三方 Flutter 插件上需要 JDK 21，且每次 release 构建都会全量扫描插件源码拖慢打包。
        checkReleaseBuilds = false
    }

    packaging {
        jniLibs {
            useLegacyPackaging = true
        }
    }

    buildTypes {
        debug {
            ndk.abiFilters.clear()
            ndk.abiFilters.add(debugAbiEnv ?: "arm64-v8a")
            // 与正式签名包共存，便于日常 ./zb debug run 热重载而不覆盖正式版数据。
            applicationIdSuffix = ".debug"
            manifestPlaceholders["appLabel"] = "零拍 Dev"
        }
        release {
            ndk.abiFilters.clear()
            ndk.abiFilters.add("arm64-v8a")
            // 优先使用固定 release 签名（通过环境变量或未入库的 android/key.properties 注入）；
            // 未配置时回退 debug 签名，方便本地开发快速验证。
            signingConfig = if (hasReleaseSigning) {
                signingConfigs.getByName("release")
            } else {
                signingConfigs.getByName("debug")
            }
        }
    }
}

// AGP merges default and build type filters. Drop the inherited arm64 JNI
// libraries when packaging an x86_64 debug APK.
androidComponents {
    onVariants(selector().withBuildType("debug")) { variant ->
        if (debugAbiEnv == "x86_64") {
            variant.packaging.jniLibs.excludes.add("**/arm64-v8a/*.so")
        }
    }
}

kotlin {
    compilerOptions {
        jvmTarget = org.jetbrains.kotlin.gradle.dsl.JvmTarget.JVM_17
    }
}

flutter {
    source = "../.."
}

// Exclude the 6 unused Lucide variable fonts (~1.5 MB compressed); the app only
// references static LucideIcons.* glyphs backed by tree-shaken lucide.ttf.
tasks.matching { it.name.startsWith("copyFlutterAssets") }.configureEach {
    inputs.property("excludeLucideVariableFonts", true)
    doLast {
        outputs.files.files.forEach { root ->
            if (!root.exists()) return@forEach
            root.walkTopDown()
                .filter { it.isFile && it.name.startsWith("LucideVariable-w") && it.name.endsWith(".ttf") }
                .forEach { it.delete() }
        }
    }
}

dependencies {
    implementation("androidx.media3:media3-exoplayer:1.9.2")
    implementation("androidx.media3:media3-exoplayer-hls:1.9.2")
    testImplementation("junit:junit:4.13.2")
}
