<?php
namespace App;

interface Greeter { public function greet(string $name): string; }

class UserService implements Greeter {
    private const VERSION = "1.0";
    public string $name = "x";
    public function greet(string $who): string { return helper($who); }
}

function helper(string $s): string { return "hi " . $s; }
