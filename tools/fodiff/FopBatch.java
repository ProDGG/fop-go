import java.io.*;
import java.nio.charset.StandardCharsets;
import java.nio.file.*;
import javax.xml.transform.*;
import javax.xml.transform.sax.SAXResult;
import javax.xml.transform.stream.StreamSource;
import org.apache.fop.apps.*;

/**
 * Renders the XSL-FO files named on standard input ("in.fo TAB out.pdf" per
 * line) with Apache FOP and answers "ok" or "error ..." for each. Started by
 * tools/fodiff: java -cp 'fop/lib/*' FopBatch.java fop.xconf
 */
public final class FopBatch {
    public static void main(String[] a) throws Exception {
        java.util.logging.LogManager.getLogManager().reset();
        PrintStream answers = System.out;
        System.setOut(System.err);
        FopFactory factory = FopFactory.newInstance(new File(a[0]));
        TransformerFactory tf = TransformerFactory.newInstance();
        BufferedReader in = new BufferedReader(new InputStreamReader(System.in, StandardCharsets.UTF_8));
        for (String line; (line = in.readLine()) != null; ) {
            String[] f = line.split("\t");
            String res = "ok";
            try (OutputStream out = new BufferedOutputStream(Files.newOutputStream(Path.of(f[1])))) {
                FOUserAgent ua = factory.newFOUserAgent();
                ua.getEventBroadcaster().addEventListener(e -> { });
                Fop fop = factory.newFop(MimeConstants.MIME_PDF, ua, out);
                tf.newTransformer().transform(new StreamSource(new File(f[0])), new SAXResult(fop.getDefaultHandler()));
            } catch (Throwable e) {
                res = "error " + String.valueOf(e).replace('\n', ' ');
            }
            answers.println(res);
            answers.flush();
        }
    }
}
