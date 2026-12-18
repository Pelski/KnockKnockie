package media.togi.knockknockie.model

import media.togi.knockknockie.api.ApprovalScope

/**
 * What the primary "Let in" button of one paired server approves: how long, and for what. Out of the box one hour and
 * only the application the knock was for; the person changes it per server, on purpose, from the options of "Let in".
 */
data class LetInDefaults(
    val duration: LetInDuration = LetInDuration.Hour1,
    val scope: ApprovalScope = ApprovalScope.App,
) {
    /** The stored form, e.g. `3600:app`. */
    fun encode(): String = "${duration.seconds}:${scope.wire}"

    companion object {
        val Initial = LetInDefaults()

        /**
         * Reads [encode]'s output. Anything that is not exactly that (nothing stored, an older or damaged value) is the
         * initial defaults, never a half-read one: a broken value must not widen what a tap approves.
         */
        fun decode(text: String?): LetInDefaults {
            val parts = text?.split(':') ?: return Initial
            if (parts.size != 2) return Initial
            val duration = parts[0].toIntOrNull()?.let { seconds -> LetInDuration.entries.firstOrNull { it.seconds == seconds } } ?: return Initial
            val scope = ApprovalScope.entries.firstOrNull { it.wire == parts[1] } ?: return Initial
            return LetInDefaults(duration, scope)
        }
    }
}
