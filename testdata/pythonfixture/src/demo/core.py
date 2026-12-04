VERSION = 1

class Base:
    def meth(self): pass
    class Inner:
        def deep(self): pass

def helper(a: int) -> str:
    return str(a)

def caller():
    helper(1)
