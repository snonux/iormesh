package demo;

import java.net.InetAddress;
import java.net.ServerSocket;
import java.net.Socket;
import java.util.ArrayList;
import java.util.List;

public final class Calls {
    public static void main(String[] args) throws Exception {
        Library lib = new Library();
        try (ServerSocket server = new ServerSocket(0, 1, InetAddress.getLoopbackAddress());
             Socket client = new Socket(server.getInetAddress(), server.getLocalPort());
             Socket socket = server.accept()) {
            lib.outgoing = client;
            for (String path : List.of("/ok", "/open", "/deny", "/bearer", "/bearer-deny",
                    "/basic", "/none", "/nested", "/broken")) {
                client.getOutputStream().write(1);
                socket.getInputStream().read();
                lib.handle(new Library.Request(socket, path, "billing"));
                socket.getOutputStream().write(1);
                client.getInputStream().read();
            }
            lib.retry(client, new Library.Account("retry"));
            lib.wrapped(new Library.Account("wrapped"));
            lib.uncovered(new Library.Account("uncovered"));
            new Library.Alternate().alternate(new Library.Addresses(
                    socket.getLocalSocketAddress(), socket.getRemoteSocketAddress()));
            for (String opaque : List.of("Bearer synthetic-password", "Basic synthetic-signature",
                    "synthetic.header.payload")) {
                lib.handle(new Library.Request(socket, "/ok", opaque));
            }
            List<Thread> workers = new ArrayList<>();
            for (int i = 0; i < 8; i++) {
                int worker = i;
                Thread thread = new Thread(() -> {
                    for (int j = 0; j < 125; j++) {
                        lib.handle(new Library.Request(socket, "/load", "service-" + (worker % 3)));
                    }
                });
                workers.add(thread);
                thread.start();
            }
            for (Thread worker : workers) { worker.join(); }
        }
        System.out.println("ok");
        System.in.read();
    }
}
