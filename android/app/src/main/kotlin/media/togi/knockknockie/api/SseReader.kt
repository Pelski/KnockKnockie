package media.togi.knockknockie.api

import java.io.BufferedReader

/** Reads a Server-Sent Events stream and calls [onEvent] with the name of every event (blank name = "message"). */
object SseReader {
    private const val MAX_LINE = 16 * 1024

    fun read(reader: BufferedReader, onEvent: (String) -> Unit) {
        var name = ""
        var hasData = false
        while (true) {
            val line = readLine(reader) ?: return
            when {
                line.isEmpty() -> {
                    // A blank line ends an event; one with neither a name nor data is nothing.
                    if (name.isNotEmpty() || hasData) onEvent(name.ifEmpty { "message" })
                    name = ""
                    hasData = false
                }
                line.startsWith(":") -> Unit // a comment: the keepalive
                else -> {
                    val colon = line.indexOf(':')
                    val field = if (colon < 0) line else line.substring(0, colon)
                    val value = if (colon < 0) "" else line.substring(colon + 1).removePrefix(" ")
                    when (field) {
                        "event" -> name = value
                        "data" -> hasData = true
                    }
                }
            }
        }
    }

    /** A line without its terminator; a line longer than the cap is a protocol error rather than memory growth. */
    private fun readLine(reader: BufferedReader): String? {
        val builder = StringBuilder()
        while (true) {
            val c = reader.read()
            if (c < 0) return if (builder.isEmpty()) null else builder.toString()
            when (c.toChar()) {
                '\n' -> return builder.toString()
                '\r' -> {
                    reader.mark(1)
                    if (reader.read() != '\n'.code) reader.reset()
                    return builder.toString()
                }
                else -> builder.append(c.toChar())
            }
            if (builder.length > MAX_LINE) throw java.io.IOException("event stream line too long")
        }
    }
}
