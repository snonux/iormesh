package demo;

import java.net.InetAddress;
import java.net.ServerSocket;
import java.net.Socket;
import java.util.Arrays;
import java.util.concurrent.locks.LockSupport;

/** Batches amortize nanoTime. Last second checks sustained traffic. */
public final class Bench {
    public static void main(String[] args) throws Exception {
        Library lib = new Library();
        try (ServerSocket server = new ServerSocket(0, 1, InetAddress.getLoopbackAddress());
             Socket client = new Socket(server.getInetAddress(), server.getLocalPort());
             Socket socket = server.accept()) {
            if (!client.isConnected()) { throw new AssertionError(); }
            Library.Request r = new Library.Request(socket, "/ok", "billing");
            for (int i = 0; i < 30000; i++) { lib.handle(r); }
            long[] samples = new long[101];
            for (int i = 0; i < samples.length; i++) {
                long t = System.nanoTime();
                for (int j = 0; j < 100; j++) { lib.handle(r); }
                samples[i] = (System.nanoTime() - t) / 100;
            }
            Arrays.sort(samples);
            long start = System.nanoTime();
            for (int i = 0; i < 2000; i++) {
                LockSupport.parkNanos(start + i * 500000L - System.nanoTime());
                lib.handle(r);
            }
            System.out.println(samples[50] + " " + (System.nanoTime() - start));
            System.in.read();
        }
    }
}
