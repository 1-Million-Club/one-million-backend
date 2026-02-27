package com.example.onemillion;

import org.springframework.boot.SpringApplication;

public class TestOneMillionApplication {

    public static void main(String[] args) {
        SpringApplication.from(OneMillionApplication::main).with(TestcontainersConfiguration.class).run(args);
    }

}
