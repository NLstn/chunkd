import java.io.*;
import java.net.*;
import java.util.Properties;
import java.nio.charset.StandardCharsets;

// Local JVM fixture: read this world's configuration and answer status requests.
public class StatusServer {
    public static void main(String[] args) throws Exception {
        Properties props = new Properties();
        try (var file = new FileInputStream("server.properties")) {
            props.load(file);
        }
        int port = Integer.parseInt(props.getProperty("server-port"));
        String world = props.getProperty("motd");
        int players = world.equals("Alpha") ? 0 : 7;
        var listener = new ServerSocket(port, 8, InetAddress.getByName("127.0.0.1"));
        Thread.startVirtualThread(() -> {
            while (true) {
                try (var socket = listener.accept()) {
                    var in = new DataInputStream(socket.getInputStream());
                    if (in.readUnsignedByte() != 19) continue;
                    if (in.readUnsignedByte() != 0) continue;
                    while (in.readUnsignedByte() >= 128) {}
                    in.skipNBytes(in.readUnsignedByte());
                    if (in.readUnsignedShort() != port || in.readUnsignedByte() != 1
                        || in.readUnsignedByte() != 1 || in.readUnsignedByte() != 0) continue;
                    byte[] json = ("{\"players\":{\"online\":" + players + "}}").getBytes(StandardCharsets.UTF_8);
                    var out = socket.getOutputStream();
                    out.write(new byte[]{(byte)(json.length + 2), 0, (byte)json.length});
                    out.write(json);
                } catch (IOException e) {
                    e.printStackTrace();
                }
            }
        });
        System.out.println(world + " Done (0.01s)! For help, type help");
        var console = new BufferedReader(new InputStreamReader(System.in));
        String line;
        while ((line = console.readLine()) != null && !line.equals("stop")) {
            System.out.println(world + ": " + line);
        }
    }
}
