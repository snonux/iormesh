package demo;

import java.net.URI;
import java.net.URL;
import java.net.URLClassLoader;
import java.nio.file.Path;

/** The application in a fat jar, invisible to the launcher's loader. */
public final class Launch {
    public static void main(String[] args) throws Exception {
        URI file = Path.of(args[0]).toUri();
        URL url = URI.create("jar:" + file + "!/BOOT-INF/classes/").toURL();
        try (URLClassLoader child = new URLClassLoader(new URL[]{url}, ClassLoader.getPlatformClassLoader())) {
            child.loadClass("demo.Calls").getMethod("main", String[].class).invoke(null, (Object) new String[0]);
        }
    }
}
