package media.togi.knockknockie.model

/** The friendly name of a browser session ("Laptop Ani"): typed on this phone, kept on this phone, never sent anywhere. */
object SessionNames {
    const val MAX_LENGTH = 60

    private val whitespace = Regex("\\s+")

    /** Limit input by Unicode code points without splitting a surrogate pair. */
    fun clip(input: String): String =
        if (input.codePointCount(0, input.length) <= MAX_LENGTH) input else input.substring(0, input.offsetByCodePoints(0, MAX_LENGTH))

    /** The name to keep for what was typed: trimmed, on one line, at most [MAX_LENGTH] long; null (no name) when nothing is left. */
    fun normalize(input: String): String? = clip(input.replace(whitespace, " ").trim()).trim().ifEmpty { null }
}
