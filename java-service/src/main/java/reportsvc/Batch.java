package reportsvc;

import java.io.BufferedReader;
import java.io.InputStreamReader;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;

/**
 * Renders XHTML files named on standard input ("in.html TAB out.pdf" per line)
 * with the service's Flying Saucer set-up and answers "ok" or "error ..." for
 * each. Used by tools/fsdiff:
 *
 * <pre>java -cp report-service.jar reportsvc.Batch fonts-dir</pre>
 */
public final class Batch {
    public static void main(String[] a) throws Exception {
        org.xhtmlrenderer.util.XRLog.setLoggingEnabled(false);
        ReportRenderer r = new ReportRenderer(Path.of(".").toAbsolutePath(), Path.of(a[0]).toAbsolutePath());
        BufferedReader in = new BufferedReader(new InputStreamReader(System.in, StandardCharsets.UTF_8));
        for (String line; (line = in.readLine()) != null; ) {
            String[] f = line.split("\t");
            String res = "ok";
            try {
                Files.write(Path.of(f[1]), r.toPdf(Files.readString(Path.of(f[0]))));
            } catch (Throwable e) {
                res = "error " + String.valueOf(e).replace('\n', ' ');
            }
            System.out.println(res);
            System.out.flush();
        }
    }
}
