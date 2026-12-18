package media.togi.knockknockie.push

/** This build has no push: there is no `google-services.json`, so nothing from Firebase is compiled in. */
object PushPlatform {
    const val AVAILABLE = false

    suspend fun token(): String? = null
}
