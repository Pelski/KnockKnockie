package media.togi.knockknockie.model

/**
 * The choices of app icon. Each one is an activity alias in the manifest (`.icon.<name>`) with its own launcher entry;
 * exactly one is enabled. [Automatic] is the adaptive icon with the white background in light and the black one in dark,
 * and the default.
 */
enum class AppIcon {
    Automatic, Light, Dark, Blue, Graphite, Indigo, Orange;

    /** The class name of this icon's alias, relative to the app's namespace. */
    val aliasName: String get() = "media.togi.knockknockie.icon.$name"
}

/** What the system reports for an alias: the manifest's own setting, or the person's. */
enum class AliasState { Default, Enabled, Disabled }

/** Which icon is in use, and which switches make another one the icon, from the aliases' states. */
object IconSelection {
    /**
     * The icon in use. An alias is on when it is enabled, or when it has not been touched and the manifest has it on
     * (only [AppIcon.Automatic]). If an interrupted switch left two on, the explicit choice wins; if it left none, the
     * launcher has no entry at all, so the answer is Automatic and [changes] repairs it.
     */
    fun current(states: Map<AppIcon, AliasState>): AppIcon =
        AppIcon.entries.firstOrNull { it != AppIcon.Automatic && isOn(it, states) } ?: AppIcon.Automatic

    /**
     * The switches that make [chosen] the icon, in the order to apply them: the new alias is enabled before the others are
     * disabled, so the launcher never has none. Nothing at all when it already is the only one on.
     */
    fun changes(states: Map<AppIcon, AliasState>, chosen: AppIcon): List<Pair<AppIcon, Boolean>> {
        val on = AppIcon.entries.filter { isOn(it, states) }
        if (on == listOf(chosen)) return emptyList()
        val enable = if (isOn(chosen, states) && states[chosen] == AliasState.Enabled) emptyList() else listOf(chosen to true)
        return enable + on.filter { it != chosen }.map { it to false }
    }

    private fun isOn(icon: AppIcon, states: Map<AppIcon, AliasState>): Boolean =
        when (states[icon] ?: AliasState.Default) {
            AliasState.Enabled -> true
            AliasState.Disabled -> false
            AliasState.Default -> icon == AppIcon.Automatic
        }
}
